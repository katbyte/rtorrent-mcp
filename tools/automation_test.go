package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// The live suite runs each event and job tool against a real rTorrent; these are what it refuses before rTorrent is asked, and what it says when
// rTorrent refuses it.

// An event's actions are listed and changed by name, and an event, name or command that cannot be is refused before rTorrent is asked.
func TestEventActionsAreRefusedWhatTheyCannotDo(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	actions := map[string]any{"mine": "d.custom1.set=done", "!_timestamp": []any{"d.timestamp.finished.set_if_z", []any{"system.time"}}}
	rt.Handle("method.get", func(params []any) (any, error) {
		if params[1] == "event.download.finished" {
			return actions, nil
		}

		return map[string]any{}, nil
	})
	rt.Answer("method.set_key", 0)

	rows := acctest.Rows(t, s.Call(t, "event_list", map[string]any{"event": "finished"})["actions"], "actions")
	if len(rows) != 2 || rows[0]["name"] != "!_timestamp" || !acctest.IsBool(rows[0]["builtin"], true) || rows[1]["command"] != "d.custom1.set=done" || rows[1]["builtin"] != nil {
		t.Errorf("event_list = %v", rows)
	}
	if sent, got := sends(t, rt, s, "event_set", map[string]any{"event": "finished", "name": "mine", "command": "d.stop=", "confirm": true}); strings.Join(sent, "; ") != "method.get  event.download.finished; method.set_key  event.download.finished mine d.stop=" || got["replaces"] != "d.custom1.set=done" {
		t.Errorf("event_set sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "event_remove", map[string]any{"event": "event.download.finished", "name": "mine"}); strings.Join(sent, "; ") != "method.get  event.download.finished; method.set_key  event.download.finished mine" || len(acctest.Strs(t, got["changes"], "changes")) != 1 {
		t.Errorf("event_remove sent %v and answered %v", sent, got)
	}
	if got := s.Call(t, "event_list", map[string]any{"event": "system.startup_done"}); len(acctest.Rows(t, got["actions"], "actions")) != 0 {
		t.Errorf("an event with no actions = %v", got)
	}

	for want, c := range map[string]struct {
		tool string
		args map[string]any
	}{
		`rTorrent has no event "done"`:     {"event_set", map[string]any{"event": "done", "name": "x", "command": "d.stop="}},
		`"two words" is not an action's`:   {"event_set", map[string]any{"event": "finished", "name": "two words", "command": "d.stop="}},
		"no command was given":             {"event_set", map[string]any{"event": "finished", "name": "x", "command": " "}},
		`rTorrent has no event "whenever"`: {"event_remove", map[string]any{"event": "whenever", "name": "x"}},
	} {
		if msg := s.CallErr(t, c.tool, c.args); !strings.Contains(msg, want) {
			t.Errorf("%s %v = %q, want %q", c.tool, c.args, msg, want)
		}
	}

	rt.Refuse("method.set_key", &rtorrenttest.Fault{Code: -500, Message: "no"})
	for tool, args := range map[string]map[string]any{"event_set": {"event": "finished", "name": "x", "command": "d.stop=", "confirm": true}, "event_remove": {"event": "finished", "name": "mine"}} {
		if msg := s.CallErr(t, tool, args); !strings.Contains(msg, ": no") {
			t.Errorf("%s refused = %q", tool, msg)
		}
	}
	rt.Refuse("method.get", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	for tool, args := range map[string]map[string]any{"event_list": nil, "event_set": {"event": "finished", "name": "x", "command": "d.stop="}, "event_remove": {"event": "finished", "name": "mine"}} {
		if msg := s.CallErr(t, tool, args); !strings.Contains(msg, "unread") {
			t.Errorf("%s with the actions unread = %q", tool, msg)
		}
	}
}

// A job is written as rTorrent's config writes it, its words quoted, and what would not be read as meant is refused before rTorrent is asked.
func TestAJobIsWrittenAsRTorrentReadsIt(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("schedule", 0)
	rt.Answer("schedule.remove", 0)

	for want, args := range map[string]map[string]any{
		"schedule  watch_in_1 1 10 load.normal=\"/in 1/*.torrent\"":                                                                {"job": "watch", "folder": "/in 1/", "start": false},
		"schedule  films 1 30 load.start=\"/in/*.torrent\",\"d.directory.set=\\\"/data/a, b\\\"\",\"d.custom1.set=\\\"films\\\"\"": {"job": "watch", "folder": "/in", "directory": "/data/a, b", "label": "films", "name": "films", "every_seconds": 30},
		"schedule  low_diskspace 1 60 close_low_diskspace=1024":                                                                    {"job": "low_space", "min_free_bytes": 1024},
	} {
		if sent, got := sends(t, rt, s, "schedule_add", args); strings.Join(sent, "; ") != want || !strings.Contains(acctest.Str(got["note"]), "until rTorrent restarts") {
			t.Errorf("schedule_add %v sent %v, want %q (%v)", args, sent, want, got)
		}
	}
	if sent, got := sends(t, rt, s, "schedule_add", map[string]any{"job": "watch", "folder": "/in", "dry_run": true}); len(sent) != 0 || !acctest.IsBool(got["dry_run"], true) {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "schedule_remove", map[string]any{"name": "low_diskspace", "dry_run": true}); len(sent) != 0 || len(acctest.Strs(t, got["changes"], "changes")) != 1 {
		t.Errorf("a dry run of schedule_remove sent %v and answered %v", sent, got)
	}

	for want, args := range map[string]map[string]any{
		"every_seconds is -1":                        {"job": "watch", "folder": "/in", "every_seconds": -1},
		`folder "in" is not a folder`:                {"job": "watch", "folder": "in"},
		"holds a quote, a backslash or a line break": {"job": "watch", "folder": `/in"`},
		`label "a\"b" holds a quote`:                 {"job": "watch", "folder": "/in", "label": `a"b`},
		"low_space needs min_free_bytes":             {"job": "low_space"},
		`"cron" is not a job`:                        {"job": "cron"},
		"it names the job":                           {"job": "low_space", "min_free_bytes": 1, "name": "two words"},
	} {
		if msg := s.CallErr(t, "schedule_add", args); !strings.Contains(msg, want) {
			t.Errorf("schedule_add %v = %q, want %q", args, msg, want)
		}
	}
	if msg := s.CallErr(t, "schedule_remove", map[string]any{"name": ""}); !strings.Contains(msg, "it names the job") {
		t.Errorf("schedule_remove of no name = %q", msg)
	}

	rt.Refuse("schedule", &rtorrenttest.Fault{Code: -500, Message: "no"})
	rt.Refuse("schedule.remove", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "schedule_add", map[string]any{"job": "low_space", "min_free_bytes": 1, "spare_high": true}); !strings.Contains(msg, "the job was not added: schedule: no") {
		t.Errorf("schedule_add refused = %q", msg)
	}
	if msg := s.CallErr(t, "schedule_remove", map[string]any{"name": "low_diskspace"}); !strings.Contains(msg, "the job was not stopped: schedule.remove: no") {
		t.Errorf("schedule_remove refused = %q", msg)
	}
}
