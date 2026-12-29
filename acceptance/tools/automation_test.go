//go:build acceptance

package tools_test

import (
	"context"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
)

// testAction is the name the test gives the action it sets.
const testAction = "mcp_test"

// actionOn is the command event_list says the test's action on an event runs, or nil when there is none.
func actionOn(t *testing.T, event string) any {
	t.Helper()

	for _, a := range acctest.Rows(t, suite.Call(t, "event_list", map[string]any{"event": event, "limit": 1000})["actions"], "actions") {
		if a["name"] == testAction {
			return a["command"]
		}
	}

	return nil
}

// An action set on an event runs when it happens, is listed beside rTorrent's own, and is taken away.
func TestAnActionIsRunOnAnEvent(t *testing.T) {
	t.Cleanup(func() {
		_ = rpc.Call(context.Background(), "method.set_key", []any{"", "event.download.inserted_new", "mcp_test"}, nil)
	})

	all := acctest.Rows(t, suite.Call(t, "event_list", map[string]any{"limit": 1000})["actions"], "actions")
	if !slices.ContainsFunc(all, func(a map[string]any) bool {
		return a["event"] == "event.download.finished" && a["name"] == "!_timestamp" && acctest.IsBool(a["builtin"], true)
	}) {
		t.Errorf("event_list has not rTorrent's own action that notes when a download finished: %v", all)
	}

	set := map[string]any{"event": "inserted_new", "name": "mcp_test", "command": "d.custom.set=mcp_event,yes"}
	if got := suite.Call(t, "event_set", set); acctest.IsBool(got["set"], true) || actionOn(t, "inserted_new") != nil {
		t.Errorf("event_set without confirm = %v", got)
	}
	if got := suite.Call(t, "event_set", with(set, "confirm", true)); !acctest.IsBool(got["set"], true) || got["replaces"] != nil {
		t.Errorf("event_set = %v", got)
	}
	if got := actionOn(t, "event.download.inserted_new"); got != "d.custom.set=mcp_event,yes" {
		t.Errorf("the action set is listed as %v", got)
	}

	hash, _ := added(t, testenv.TorrentOf{Name: "event", Size: 16 << 10}, map[string]any{"start": false})
	if got := suite.Call(t, "download_get", map[string]any{"hash": hash}); acctest.Object(t, got["custom"], "custom")["mcp_event"] != "yes" {
		t.Errorf("the action did not run on the download added: %v", got["custom"])
	}

	if got := suite.Call(t, "event_set", with(with(set, "command", "d.custom.set=mcp_event,again"), "confirm", true)); got["replaces"] != "d.custom.set=mcp_event,yes" {
		t.Errorf("event_set of an action there = %v", got)
	}
	if got := suite.Call(t, "event_remove", map[string]any{"event": "inserted_new", "name": "mcp_test", "dry_run": true}); changes(t, got) != "would stop running mcp_test on event.download.inserted_new" || actionOn(t, "inserted_new") == nil {
		t.Errorf("event_remove as a dry run = %v", got)
	}
	if got := suite.Call(t, "event_remove", map[string]any{"event": "inserted_new", "name": "mcp_test"}); !strings.HasPrefix(changes(t, got), "stopped running mcp_test") || actionOn(t, "inserted_new") != nil {
		t.Errorf("event_remove = %v", got)
	}
	if got := suite.Call(t, "event_remove", map[string]any{"event": "inserted_new", "name": "mcp_test"}); !strings.Contains(acctest.Str(got["note"]), "no action named") {
		t.Errorf("event_remove of an action not there = %v", got)
	}
	if msg := suite.CallErr(t, "event_list", map[string]any{"event": "never"}); !strings.Contains(msg, `no event "never"`) {
		t.Errorf("an event rTorrent does not have = %q", msg)
	}
}

// A watched folder loads each .torrent put in it, with the label and data folder given, until the job is taken away.
func TestAWatchedFolderIsLoaded(t *testing.T) {
	tor, err := env.MakeTorrent(t.Context(), testenv.TorrentOf{Name: "watched", Size: 16 << 10})
	if err != nil {
		t.Fatal(err)
	}
	folder := path.Join(madeFolder, "watch here")
	t.Cleanup(func() {
		ctx := context.Background()
		_ = rpc.Call(ctx, "schedule.remove", []any{"", "watch_watch_here"}, nil)
		_, _ = env.Exec(ctx, "rm", "-rf", folder, tor.Data, tor.File)
	})
	if _, err := env.Exec(t.Context(), "sh", "-c", `mkdir -p "$1" && cp "$2" "$1"/ && chown -R rtorrent "$1"`, "sh", folder, tor.File); err != nil {
		t.Fatal(err)
	}

	got := suite.Call(t, "schedule_add", map[string]any{"job": "watch", "folder": folder, "directory": madeFolder, "label": "watched, by a job"})
	if got["name"] != "watch_watch_here" || !strings.HasPrefix(acctest.Str(got["command"]), `load.start="`+folder+`/*.torrent"`) {
		t.Errorf("schedule_add of a watch = %v", got)
	}

	var row map[string]any
	eventually(t, "the watched folder's torrent to be loaded", func() bool {
		for _, d := range acctest.Rows(t, suite.Call(t, "download_list", map[string]any{"limit": 1000})["downloads"], "downloads") {
			if d["name"] == "watched" {
				row = d
			}
		}

		return row != nil
	})
	removed(t, acctest.Str(row["hash"]))
	if row["label"] != "watched, by a job" || row["directory"] != madeFolder {
		t.Errorf("the download loaded from the folder = %v", row)
	}
	if got := suite.Call(t, "schedule_remove", map[string]any{"name": "watch_watch_here"}); !strings.HasPrefix(changes(t, got), "stopped the job watch_watch_here") {
		t.Errorf("schedule_remove = %v", got)
	}
}

// A low-space job stops the downloads fetching where less is free than it is given, leaving those of high priority, and audit_space says so
// where audit_downloads does not take it for data that is wrong.
func TestALowSpaceJobStopsDownloadsFetching(t *testing.T) {
	// the made-up downloads still fetching are given high priority for the while, so the job passes them by
	for _, d := range []testenv.Download{downloads.Leeching, downloads.Stuck} {
		was := acctest.Str(suite.Call(t, "download_get", map[string]any{"hash": d.Hash})["priority"])
		_ = suite.Call(t, "download_edit", map[string]any{"hashes": []string{d.Hash}, "priority": "high"})
		t.Cleanup(func() {
			_ = suite.Call(t, "download_edit", map[string]any{"hashes": []string{d.Hash}, "priority": was})
		})
	}
	hash, _ := added(t, testenv.TorrentOf{Name: "low-space", Size: 64 << 10, Missing: true}, nil)
	settles(t, hash, "downloading")
	// a tracker's answer clears what rTorrent says of a download, so its tracker is turned off once it has answered: one turned off sooner may still answer
	eventually(t, "the tracker to answer", func() bool {
		return acctest.NumOr0(acctest.Rows(t, suite.Call(t, "download_get", map[string]any{"hash": hash})["trackers"], "trackers")[0]["answered"]) > 0
	})
	_ = suite.Call(t, "tracker_edit", map[string]any{"hash": hash, "index": 0, "enabled": false})
	t.Cleanup(func() { _ = rpc.Call(context.Background(), "schedule.remove", []any{"", "low_diskspace"}, nil) })

	got := suite.Call(t, "schedule_add", map[string]any{"job": "low_space", "min_free_bytes": int64(1) << 60, "spare_high": true})
	if got["name"] != "low_diskspace" || got["command"] != "close_low_diskspace.normal=1152921504606846976" {
		t.Errorf("schedule_add of low_space = %v", got)
	}
	// the job closes a download, which leaves it started and paused
	eventually(t, "the job to stop the download", func() bool { return state(t, hash) == "paused" })
	_ = suite.Call(t, "schedule_remove", map[string]any{"name": "low_diskspace"})
	for _, d := range []testenv.Download{downloads.Leeching, downloads.Stuck} {
		if s := state(t, d.Hash); s != "downloading" {
			t.Errorf("%s, of high priority, is %s", d.Name, s)
		}
	}

	if f := finding(t, suite.Call(t, "audit_space", map[string]any{"limit": 100}), hash); f != "critical stopped_low_space" {
		t.Errorf("audit_space finds the download stopped as %q", f)
	}
	if f := finding(t, suite.Call(t, "audit_downloads", map[string]any{"limit": 100}), hash); f != "" {
		t.Errorf("audit_downloads finds the download stopped as %q", f)
	}

	// rTorrent will not go on with it until its data is checked again, which the finding says to do once there is room
	if got := suite.Call(t, "download_resume", map[string]any{"hashes": []string{hash}}); !strings.Contains(acctest.Str(got["note"]), "held back by rTorrent until its data is checked again") {
		t.Errorf("download_resume of the download stopped = %v", got)
	}
	_ = suite.Call(t, "download_check", map[string]any{"hashes": []string{hash}})
	settles(t, hash, "downloading")
}
