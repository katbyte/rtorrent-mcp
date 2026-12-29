package tools

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// asking is every tool, each that changes or deletes asking first.
var asking = Options{EnableWrite: true, EnableDelete: true, Ask: true}

// asked is a client whose user answers every question the same way, and what it was asked.
type asked struct {
	session *mcp.ClientSession
	mu      sync.Mutex
	asked   []string
}

// asker connects a client to a server registering every tool the options let in, against the stand-in, whose user answers each question with say;
// with no say the client cannot ask its user at all.
func asker(t *testing.T, rt *rtorrenttest.Server, opts Options, say string) *asked {
	t.Helper()

	conn, err := rtorrentrpc.Dial(rt.URL(), rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	m := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(m, conn, opts); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := m.Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}

	a := &asked{}
	client := &mcp.ClientOptions{}
	if say != "" {
		client.ElicitationHandler = func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			a.mu.Lock()
			defer a.mu.Unlock()

			a.asked = append(a.asked, req.Params.Message)

			return &mcp.ElicitResult{Action: say}, nil
		}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, client).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	a.session = cs

	return a
}

// call is what a tool answered, as text, and whether it was an error.
func (a *asked) call(t *testing.T, name string, args map[string]any) (text string, failed bool) {
	t.Helper()

	res, err := a.session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}

	return b.String(), res.IsError
}

// questions is what the user was asked so far.
func (a *asked) questions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]string(nil), a.asked...)
}

// seeding is a stand-in holding one download that is seeding.
func seeding(t *testing.T) *rtorrenttest.Server {
	t.Helper()

	rt := rtorrenttest.New(t)
	rt.Add(made(hashA, "seeding", nil))

	return rt
}

// With --ask, a change is put to the person at the client first, and made only on a yes. A read is never asked about.
func TestAChangeIsAskedAboutFirst(t *testing.T) {
	t.Parallel()

	stop := map[string]any{"hashes": []string{hashA}}
	rt := seeding(t)
	yes := asker(t, rt, asking, "accept")
	if text, failed := yes.call(t, "download_list", nil); failed || len(yes.questions()) != 0 {
		t.Errorf("a read = %s, asking %q", text, yes.questions())
	}
	if text, failed := yes.call(t, "download_stop", stop); failed || strings.Join(changes(rt, 0), "; ") != "d.stop "+hashA+"; d.close "+hashA {
		t.Errorf("a change said yes to = %s, sent %v", text, changes(rt, 0))
	}
	if q := yes.questions(); len(q) != 1 || !strings.Contains(q[0], "download_stop") || !strings.Contains(q[0], hashA) {
		t.Errorf("asked %q", q)
	}

	// a call the tool would refuse is refused before anyone is asked
	for _, sent := range []map[string]any{{"hashes": []string{hashA}, "zzyzx": true}, {}} {
		if text, failed := yes.call(t, "download_stop", sent); !failed || len(yes.questions()) != 1 {
			t.Errorf("a call the tool does not take = %s, asking %q", text, yes.questions())
		}
	}

	for say, says := range map[string]string{"decline": "did not say yes", "cancel": "did not say yes", "": "cannot ask its user"} {
		rt := seeding(t)
		text, failed := asker(t, rt, asking, say).call(t, "download_stop", stop)
		if !failed || !strings.Contains(text, says) || len(changes(rt, 0)) != 0 {
			t.Errorf("a change answered %q = %s, sent %v", say, text, changes(rt, 0))
		}
	}
}

// A call that only says what it would do is not asked about: a dry run, and a delete not given confirm. The person is not shown confirm.
func TestAPreviewIsNotAskedAbout(t *testing.T) {
	t.Parallel()

	rt := seeding(t)
	a := asker(t, rt, asking, "accept")
	if text, failed := a.call(t, "download_stop", map[string]any{"hashes": []string{hashA}, "dry_run": true}); failed || len(a.questions()) != 0 || len(changes(rt, 0)) != 0 {
		t.Errorf("a dry run = %s, asking %q", text, a.questions())
	}
	if text, failed := a.call(t, "download_remove", map[string]any{"hashes": []string{hashA}}); failed || !strings.Contains(text, "would_go") || len(a.questions()) != 0 {
		t.Errorf("a delete not given confirm = %s, asking %q", text, a.questions())
	}

	a.call(t, "download_remove", map[string]any{"hashes": []string{hashA}, "confirm": true})
	if q := a.questions(); len(q) != 1 || !strings.Contains(q[0], "download_remove") || strings.Contains(q[0], "confirm") || strings.Join(changes(rt, 0), "; ") != "d.erase "+hashA {
		t.Errorf("asked %q, and sent %v", q, changes(rt, 0))
	}
}

// --ask registers nothing of its own: beside --enable-write alone a change is asked about, and there is no delete to ask about.
func TestAskOnlyAsksAboutWhatTheFlagsRegister(t *testing.T) {
	t.Parallel()

	rt := seeding(t)
	a := asker(t, rt, Options{EnableWrite: true, Ask: true}, "decline")
	if text, failed := a.call(t, "download_stop", map[string]any{"hashes": []string{hashA}}); !failed || !strings.Contains(text, "did not say yes") || len(a.questions()) != 1 || len(changes(rt, 0)) != 0 {
		t.Errorf("a change said no to = %s, asking %q, sent %v", text, a.questions(), changes(rt, 0))
	}

	listed, err := a.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(listed.Tools, func(tool *mcp.Tool) bool { return tool.Name == "download_remove" || tool.Name == "command_run" }) {
		t.Error("a delete was registered with no --enable-delete")
	}
}

// A tool whose change is more or less than its kind says tells the person so in its own words, and one whose risk lies in how it is called tells
// what is at stake in that call. It is on the first line, which a client that cuts a question short still shows.
func TestAQuestionSaysWhatTheChangeRisks(t *testing.T) {
	t.Parallel()

	a := asker(t, seeding(t), asking, "decline")
	hashes := []string{hashA}
	for _, c := range []struct {
		tool string
		args map[string]any
		says string
	}{
		{"tracker_add", map[string]any{"hashes": hashes, "url": "http://tracker.example.net/announce"}, "It only adds."},
		{"download_stop", map[string]any{"hashes": hashes}, toolHints["download_stop"].Risk},
		{"setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": 50}, toolHints["setting_set"].Risk},
		{"command_run", map[string]any{"command": "system.client_version", "confirm": true}, toolHints["command_run"].Risk},
		{"download_remove", map[string]any{"hashes": hashes, "delete_data": true, "confirm": true}, "Its data goes too, for good."},
		{"download_remove", map[string]any{"hashes": hashes, "confirm": true}, "Its data stays where it is."},
		{"download_move", map[string]any{"hashes": hashes, "directory": "/data/elsewhere"}, "Its data moves, and it stops while it does."},
		{"download_move", map[string]any{"hashes": hashes, "directory": "/data/elsewhere", "move_data": false}, "No data moves; rTorrent is only told where it is."},
		{"peer_edit", map[string]any{"hash": hashA, "id": "ab", "action": "ban"}, "The peer is cut off and not taken again for that download."},
		{"peer_edit", map[string]any{"hash": hashA, "id": "ab", "action": "disconnect"}, "The peer is cut off, and may connect again."},
		{"peer_edit", map[string]any{"hash": hashA, "id": "ab", "action": "unban"}, "The peer may connect again."},
		{"peer_edit", map[string]any{"hash": hashA, "id": "ab", "action": "snub"}, "It only changes whether anything is sent to the peer."},
	} {
		before := len(a.questions())
		a.call(t, c.tool, c.args)
		if q := a.questions(); len(q) != before+1 || !strings.HasSuffix(strings.Split(q[before], "\n")[0], "? "+c.says) {
			t.Errorf("%s %v asked %q, want it to say %q", c.tool, c.args, q[before:], c.says)
		}
	}
}

// Every write tool has hints decided for it, and every tool hinted or given a say over its question is one there is, so the lists keep up with
// the tools.
func TestEveryWriteToolIsHinted(t *testing.T) {
	t.Parallel()

	all, err := Describe(Options{EnableWrite: true, EnableDelete: true, Toolsets: []string{mcpregistry.All}})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, tool := range all {
		kinds[tool.Name] = tool.Kind
		if _, hinted := toolHints[tool.Name]; tool.Kind == "write" && !hinted {
			t.Errorf("%s is a write tool with no hints of its own", tool.Name)
		}
	}
	for name, h := range toolHints {
		if kinds[name] == "" || kinds[name] == "read" || (kinds[name] == "delete" && h.Risk == "") {
			t.Errorf("%s is hinted, and is a %q tool", name, kinds[name])
		}
	}
	for name := range beforeAsk {
		if kinds[name] == "" || kinds[name] == "read" {
			t.Errorf("%s has a say over its question, and is a %q tool", name, kinds[name])
		}
	}
}
