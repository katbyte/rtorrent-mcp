//go:build acceptance

package rtorrent_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// The client has a method for every command rTorrent lists, and rTorrent lists every command the client has. A command it lists and the
// client has none for must be one rTorrent will not run over RPC, which each is called to show.
func TestTheClientHasEveryCommandTheServerLists(t *testing.T) {
	c := live(t)
	conn, err := env.Connect(rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := c.SystemListMethods(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{}
	for _, op := range rtorrent.Operations {
		methods[op.Method] = true
		if !slices.Contains(listed.Answer, op.Method) {
			t.Errorf("the client has %s, which rTorrent does not list", op.Method)
		}
	}

	var notOffered []string
	for _, name := range listed.Answer {
		switch {
		case methods[name]:
		case name == "system.multicall":
			// XML-RPC's own, which rTorrent answers outside its list of commands; Conn.Multicall sends it
		case strings.HasPrefix(name, "fi."):
			// run on a place in a download's file tree, which no target a caller sends can name
			err := conn.Call(t.Context(), name, []any{downloads.Private.Hash + ":f0"}, nil)
			if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.ErrName != "EINVAL" {
				t.Errorf("%s answered %v run on a file, want it refused for the wrong kind of target", name, err)
			}
		default:
			// run on a download rTorrent does not have, so a command it does offer is refused for that before it does anything
			notOffered = append(notOffered, name)
			err := conn.Call(t.Context(), name, []any{strings.Repeat("0", 40)}, nil)
			if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.ErrName != "ENOSYS" {
				t.Errorf("rTorrent lists %s and the client has no method for it, yet it answered %v, not that it does not offer it over RPC", name, err)
			}
		}
	}
	t.Logf("rTorrent lists %d commands: the client has %d, and %d it does not offer over RPC: %s", len(listed.Answer), len(rtorrent.Operations), len(notOffered), strings.Join(notOffered, ", "))
}

// Several commands go in one request, each answered or refused on its own.
func TestMulticallAnswersEachCommandOnItsOwn(t *testing.T) {
	conn, err := env.Connect(rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}

	var name, version string
	var size int64
	errs, err := conn.Multicall(t.Context(), []rtorrentrpc.Request{
		{Method: "d.name", Params: []any{downloads.Seeding.Hash}},
		{Method: "system.client_version", Params: []any{""}},
		{Method: "d.name", Params: []any{strings.Repeat("0", 40)}},
		{Method: "d.size_bytes", Params: []any{downloads.Private.Hash}},
	}, []any{&name, &version, nil, &size})
	if err != nil {
		t.Fatal(err)
	}

	if errs[0] != nil || name != downloads.Seeding.Name {
		t.Errorf("d.name answered %q (%v), want %q", name, errs[0], downloads.Seeding.Name)
	}
	if errs[1] != nil || !strings.HasPrefix(version, "0.16.") {
		t.Errorf("system.client_version answered %q (%v), want 0.16.x", version, errs[1])
	}
	if ce, ok := errors.AsType[*client.CallError](errs[2]); !ok || !client.IsNotFound(ce) {
		t.Errorf("d.name of a download rTorrent does not have answered %v, want it refused as not found", errs[2])
	}
	if errs[3] != nil || size != 262144+131072+65536 {
		t.Errorf("d.size_bytes of the folder answered %d (%v), want the three files' size", size, errs[3])
	}
}

// Each multicall answers a row for each download, file, tracker or peer, of what each command answers on it.
func TestEachMulticallAnswersARowForEach(t *testing.T) {
	c := live(t)
	ctx := t.Context()

	got, err := c.DMulticall2(ctx, "", []any{testenv.View, "d.hash=", "d.name="})
	if err != nil || len(got.Answer) != 5 {
		t.Fatalf("d.multicall2 of the made-up downloads' view answered %v (%v), want a row for each of the five", got.Answer, err)
	}

	files, err := c.FMulticall(ctx, downloads.Private.Hash, []any{"", "f.path=", "f.size_bytes="})
	if err != nil || fmt.Sprint(files.Answer) != "[[one.bin 262144] [three.txt 65536] [two.bin 131072]]" {
		t.Errorf("f.multicall of the folder answered %v (%v), want its three files and their sizes", files.Answer, err)
	}

	trackers, err := c.TMulticall(ctx, downloads.Seeding.Hash, []any{"", "t.url="})
	if err != nil || len(trackers.Answer) != 1 || !strings.HasSuffix(fmt.Sprint(trackers.Answer[0]...), "/announce") {
		t.Errorf("t.multicall answered %v (%v), want the one tracker", trackers.Answer, err)
	}

	peers, err := c.PMulticall(ctx, downloads.Leeching.Hash, []any{"", "p.port="})
	if err != nil || fmt.Sprint(peers.Answer) != "[[50001]]" {
		t.Errorf("p.multicall of the download fetched from the seeder answered %v (%v), want the seeder's port", peers.Answer, err)
	}

	// no view is main, which holds every download, and a command without = is refused
	none, err := c.DMulticall2(ctx, "", []any{"", "d.hash="})
	main, mainErr := c.DMulticall2(ctx, "", []any{"main", "d.hash="})
	if err != nil || mainErr != nil || len(none.Answer) < 5 || fmt.Sprint(none.Answer) != fmt.Sprint(main.Answer) {
		t.Errorf("d.multicall2 of no view answered %v (%v), want what main answers: %v (%v)", none.Answer, err, main.Answer, mainErr)
	}
	_, err = c.DMulticall2(ctx, "", []any{testenv.View, "d.name"})
	if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.Message != "Could not find '=' in command 'd.name'." {
		t.Errorf("d.multicall2 of a command without = answered %v, want it refused", err)
	}
}
