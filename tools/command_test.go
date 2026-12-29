package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// The commands are listed by name with whether each only reads, narrowed by part of a name or to the reads, a page at a time.
func TestCommandListNamesEachCommandAndWhetherItReads(t *testing.T) {
	t.Parallel()

	_, s := standIn(t)

	got := s.Call(t, "command_list", map[string]any{"name": "d.custom"})
	names := map[string]bool{}
	for _, row := range acctest.Rows(t, got["commands"], "commands") {
		names[acctest.Str(row["name"])] = acctest.IsBool(row["reads"], true)
	}
	if reads, ok := names["d.custom.items"]; !ok || !reads || names["d.custom.set"] {
		t.Errorf("command_list d.custom = %v", names)
	}
	if _, listed := names["d.custom.set"]; !listed {
		t.Errorf("command_list d.custom left out d.custom.set: %v", names)
	}

	got = s.Call(t, "command_list", map[string]any{"name": "d.custom", "reads_only": true, "limit": 1})
	if rows := acctest.Rows(t, got["commands"], "commands"); len(rows) != 1 || got["total"] == float64(len(names)) {
		t.Errorf("the reads of d.custom, a page of one = %v", got)
	}
}

// command_read runs only what changes nothing, and command_run runs anything, only with confirm.
func TestCommandsAreRunOnlyAsTheirToolAllows(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", nil))
	rt.Answer("view.size", 5)

	if got := s.Call(t, "command_read", map[string]any{"command": "d.name", "target": hashA}); got["answer"] != "alpha" {
		t.Errorf("command_read d.name = %v", got)
	}
	if got := s.Call(t, "command_read", map[string]any{"command": "view.size", "arguments": []any{"main"}}); got["answer"] != float64(5) {
		t.Errorf("command_read view.size = %v", got)
	}

	sent, got := sends(t, rt, s, "command_run", map[string]any{"command": "d.stop", "target": hashA})
	if len(sent) > 0 || !acctest.IsBool(got["ran"], false) || !strings.Contains(acctest.Str(got["note"]), "call again with confirm to run d.stop") {
		t.Errorf("command_run without confirm sent %v and answered %v", sent, got)
	}
	sent, got = sends(t, rt, s, "command_run", map[string]any{"command": "d.stop", "target": hashA, "confirm": true})
	if strings.Join(sent, "; ") != "d.stop "+hashA || !acctest.IsBool(got["ran"], true) || got["answer"] != float64(0) {
		t.Errorf("command_run sent %v and answered %v", sent, got)
	}

	for want, call := range map[string]struct {
		tool string
		args map[string]any
	}{
		`rTorrent offers no command "d.nope"`:                       {"command_read", map[string]any{"command": "d.nope"}},
		"d.stop changes something, so command_read does not run it": {"command_read", map[string]any{"command": "d.stop", "target": hashA}},
		`rTorrent offers no command "rm"`:                           {"command_run", map[string]any{"command": "rm", "confirm": true}},
		"d.name: invalid parameters: info-hash not found":           {"command_read", map[string]any{"command": "d.name", "target": hashB}},
		"d.start: invalid parameters: info-hash not found":          {"command_run", map[string]any{"command": "d.start", "target": hashB, "confirm": true}},
	} {
		if msg := s.CallErr(t, call.tool, call.args); !strings.Contains(msg, want) {
			t.Errorf("%s %v = %q, want %q", call.tool, call.args, msg, want)
		}
	}
	rt.Refuse("view.size", &rtorrenttest.Fault{Code: -500, Message: "no view"})
	if msg := s.CallErr(t, "command_read", map[string]any{"command": "view.size", "arguments": []any{"x"}}); !strings.Contains(msg, "no view") {
		t.Errorf("a read refused = %q", msg)
	}
}
