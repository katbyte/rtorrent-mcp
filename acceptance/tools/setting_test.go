//go:build acceptance

package tools_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
)

// Every setting reads with nothing given, as setting_list reads them all in one request, and one is set and set back.
func TestSettingsAreListedAndSet(t *testing.T) {
	all := suite.Call(t, "setting_list", map[string]any{"limit": 1000})
	if acctest.NumOr0(all["total"]) < 100 || all["next_offset"] != nil {
		t.Errorf("setting_list = %d settings, want every one of them on one page", len(acctest.Rows(t, all["settings"], "settings")))
	}

	rows := acctest.Rows(t, suite.Call(t, "setting_list", map[string]any{"name": "max_peers.normal"})["settings"], "settings")
	if len(rows) != 1 || rows[0]["name"] != "throttle.max_peers.normal" {
		t.Fatalf("setting_list max_peers.normal = %v", rows)
	}
	was := acctest.NumOr0(rows[0]["value"])
	t.Cleanup(func() {
		_ = rpc.Call(context.Background(), "throttle.max_peers.normal.set", []any{"", int64(was)}, nil)
	})

	got := suite.Call(t, "setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": was + 1})
	if got["before"] != float64(was) || got["after"] != float64(was+1) {
		t.Errorf("setting_set = %v, want it %v before and %v after", got, was, was+1)
	}
	if got := suite.Call(t, "setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": was + 1}); !strings.Contains(acctest.Str(got["note"]), "already") {
		t.Errorf("setting what is set = %v", got)
	}
	if got := suite.Call(t, "setting_set", map[string]any{"name": "session.name", "value": "mcp-test", "dry_run": true}); changes(t, got) != "would set session.name to mcp-test" {
		t.Errorf("a dry run of a text setting = %v", got)
	}
}

// A named throttle is made at the limits given, in whole KB, and all of rTorrent is limited in bytes.
func TestThrottlesAreSet(t *testing.T) {
	if got := suite.Call(t, "throttle_set", map[string]any{"name": "made", "down": 100 << 10, "up": 1000}); len(acctest.Strs(t, got["changes"], "changes")) != 2 {
		t.Errorf("throttle_set of a named throttle = %v", got)
	}
	for command, want := range map[string]float64{"throttle.down.max": 100 << 10, "throttle.up.max": 1 << 10} {
		if got := suite.Call(t, "command_read", map[string]any{"command": command, "arguments": []any{"made"}}); got["answer"] != want {
			t.Errorf("%s of the throttle made = %v, want %v", command, got["answer"], want)
		}
	}

	// all of rTorrent is set to what it is already, which changes nothing a test would notice
	rows := acctest.Rows(t, suite.Call(t, "setting_list", map[string]any{"name": "throttle.global_down.max_rate"})["settings"], "settings")
	was := int64(acctest.NumOr0(rows[0]["value"]))
	if got := suite.Call(t, "throttle_set", map[string]any{"down": was}); !strings.HasPrefix(changes(t, got), "limited all of rTorrent down to") {
		t.Errorf("throttle_set of all of rTorrent = %v", got)
	}
	if rows := acctest.Rows(t, suite.Call(t, "setting_list", map[string]any{"name": "throttle.global_down.max_rate"})["settings"], "settings"); int64(acctest.NumOr0(rows[0]["value"])) != was {
		t.Errorf("the limit on all of rTorrent = %v, want %d", rows[0], was)
	}
}

// Views are listed with how many downloads each holds, a view without a filter holds only what is put in it, and one with a filter what it
// lets through.
func TestViewsAreListedAndMade(t *testing.T) {
	_ = suite.Call(t, "view_add", map[string]any{"name": "made"})
	got := suite.Call(t, "view_add", map[string]any{"name": "made_done", "filter": "d.complete="})
	if !strings.Contains(changes(t, got), "made the view made_done") && !strings.Contains(acctest.Str(got["note"]), "already") {
		t.Errorf("view_add with a filter = %v", got)
	}

	sizes := map[string]int{}
	for _, v := range acctest.Rows(t, suite.Call(t, "view_list", nil)["views"], "views") {
		sizes[acctest.Str(v["name"])] = acctest.NumOr0(v["downloads"])
	}
	if sizes["main"] < 5 || sizes[testenv.View] != 5 || sizes["made"] != 0 || sizes["made_done"] < 2 {
		t.Errorf("view_list = %v, want main, the five made-up downloads in theirs, none in made, and the complete ones in made_done", sizes)
	}
	if !slices.Contains(acctest.Strs(t, suite.Call(t, "command_read", map[string]any{"command": "view.list"})["answer"], "views"), "made_done") {
		t.Error("view.list does not name the view made")
	}
}

// The session is saved, and rTorrent's commands are listed, read and run.
func TestTheSessionIsSavedAndCommandsAreRun(t *testing.T) {
	if got := suite.Call(t, "session_save", nil); !strings.HasPrefix(changes(t, got), "saved every download's state to /session") {
		t.Errorf("session_save = %v", got)
	}

	got := suite.Call(t, "command_list", map[string]any{"name": "d.custom", "reads_only": true})
	if rows := acctest.Rows(t, got["commands"], "commands"); len(rows) < 3 || !acctest.IsBool(rows[0]["reads"], true) {
		t.Errorf("command_list of the reads of d.custom = %v", got)
	}
	if got := suite.Call(t, "command_read", map[string]any{"command": "d.name", "target": downloads.Seeding.Hash}); got["answer"] != downloads.Seeding.Name {
		t.Errorf("command_read d.name = %v", got)
	}
	if got := suite.Call(t, "command_read", map[string]any{"command": "d.custom", "target": downloads.Seeding.Hash, "arguments": []any{testenv.Custom}}); got["answer"] != downloads.Seeding.Name {
		t.Errorf("command_read d.custom = %v", got)
	}

	hash, _ := added(t, testenv.TorrentOf{Name: "commands", Size: 16 << 10}, map[string]any{"start": false})
	if got := suite.Call(t, "command_run", map[string]any{"command": "d.custom.set", "target": hash, "arguments": []any{"ran", "yes"}}); acctest.IsBool(got["ran"], true) {
		t.Errorf("command_run without confirm = %v", got)
	}
	if got := suite.Call(t, "command_run", map[string]any{"command": "d.custom.set", "target": hash, "arguments": []any{"ran", "yes"}, "confirm": true}); !acctest.IsBool(got["ran"], true) {
		t.Errorf("command_run = %v", got)
	}
	if got := suite.Call(t, "download_get", map[string]any{"hash": hash}); acctest.Object(t, got["custom"], "custom")["ran"] != "yes" {
		t.Errorf("what command_run set = %v", got["custom"])
	}
	if msg := suite.CallErr(t, "command_read", map[string]any{"command": "d.erase", "target": hash}); !strings.Contains(msg, "changes something") {
		t.Errorf("command_read of a command that changes something = %q", msg)
	}
}

// settingNow is what setting_list says one setting is set to.
func settingNow(t *testing.T, name string) any {
	t.Helper()

	for _, row := range acctest.Rows(t, suite.Call(t, "setting_list", map[string]any{"name": name})["settings"], "settings") {
		if row["name"] == name {
			return row["value"]
		}
	}
	t.Fatalf("setting_list has no %s", name)

	return nil
}

// Encryption and DHT's mode, which rTorrent reads and sets its own way, are listed and set as any other setting is.
func TestEncryptionAndDHTAreSettings(t *testing.T) {
	for _, c := range []struct{ name, was, to, after string }{
		{"protocol.encryption", "handshake_allow,stream_allow", "handshake_prefer, stream_require", "handshake_prefer,stream_require"},
		{"dht.mode", "disable", "off", "off"},
	} {
		// an older rTorrent has no command that reads how it encrypts
		if !offers(t, c.name) && c.name == "protocol.encryption" {
			continue
		}
		if got := settingNow(t, c.name); got != c.was {
			t.Fatalf("%s = %v, want %s as the test rTorrent's config sets it", c.name, got, c.was)
		}
		t.Cleanup(func() { _ = suite.Call(t, "setting_set", map[string]any{"name": c.name, "value": c.was}) })

		if got := suite.Call(t, "setting_set", map[string]any{"name": c.name, "value": c.to}); got["before"] != c.was || got["after"] != c.after {
			t.Errorf("setting_set %s = %v", c.name, got)
		}
		if got := suite.Call(t, "setting_set", map[string]any{"name": c.name, "value": c.to}); !strings.Contains(acctest.Str(got["note"]), "already") {
			t.Errorf("setting %s to what it is = %v", c.name, got)
		}
	}
	if msg := suite.CallErr(t, "setting_set", map[string]any{"name": "dht.mode", "value": "sometimes"}); !strings.Contains(msg, "dht.mode was not set") {
		t.Errorf("a mode rTorrent does not have = %q", msg)
	}
}

// Downloads seeding in the ratio's view are stopped once they reach its limits, and the limits and view are put back as they were.
func TestTheRatioStopsDownloadsSeeding(t *testing.T) {
	was := map[string]any{}
	for _, name := range []string{"group.seeding.ratio.min", "group.seeding.ratio.max", "group.seeding.ratio.upload", "group.seeding.view"} {
		was[name] = settingNow(t, name)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_ = rpc.Call(ctx, "group.seeding.ratio.disable", []any{""}, nil)
		for name, v := range was {
			if n, isNumber := v.(float64); isNumber {
				v = int64(n)
			}
			_ = rpc.Call(ctx, name+".set", []any{"", v}, nil)
		}
	})

	_ = suite.Call(t, "view_add", map[string]any{"name": "ratio_test"})
	hash, _ := added(t, testenv.TorrentOf{Name: "ratio", Size: 16 << 10}, map[string]any{"views": []string{"ratio_test"}})
	settles(t, hash, "seeding")

	limits := map[string]any{"min_ratio": 0, "max_ratio": 0, "min_upload_bytes": 0, "view": "ratio_test", "stop": true}
	if got := suite.Call(t, "ratio_set", with(limits, "dry_run", true)); acctest.IsBool(got["dry_run"], false) || len(acctest.Strs(t, got["changes"], "changes")) != 5 {
		t.Errorf("ratio_set as a dry run = %v", got)
	}
	got := suite.Call(t, "ratio_set", limits)
	if got["min_ratio"] != float64(0) || got["view"] != "ratio_test" || !strings.Contains(changes(t, got), "had rTorrent stop downloads that reach the limits") {
		t.Errorf("ratio_set = %v", got)
	}
	eventually(t, "the ratio to stop the download", func() bool { return state(t, hash) == "stopped" })
	if settingNow(t, "group.seeding.view") != "ratio_test" {
		t.Errorf("the ratio's view is %v", settingNow(t, "group.seeding.view"))
	}
	for _, d := range []testenv.Download{downloads.Seeding, downloads.Private} {
		if s := state(t, d.Hash); s != "seeding" {
			t.Errorf("%s, in no view the ratio stops, is %s", d.Name, s)
		}
	}

	if got := suite.Call(t, "ratio_set", map[string]any{"stop": false, "min_ratio": 2, "view": "seeding"}); got["min_ratio"] != float64(2) || got["view"] != "seeding" {
		t.Errorf("ratio_set back = %v", got)
	}
	if msg := suite.CallErr(t, "ratio_set", map[string]any{"view": "no_such_view"}); !strings.Contains(msg, `no view "no_such_view"`) {
		t.Errorf("a view rTorrent does not have = %q", msg)
	}
}

// with is args with one more.
func with(args map[string]any, key string, v any) map[string]any {
	out := maps.Clone(args)
	out[key] = v

	return out
}
