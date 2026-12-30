package tools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// The settings are rTorrent's own values that a .set beside them changes, and none of a download, file, tracker, peer or choke group's.
func TestTheSettingsAreRTorrentsOwnValuesThatCanBeSet(t *testing.T) {
	t.Parallel()

	names := settingNames()
	for _, want := range []string{"directory.default", "throttle.max_peers.normal", "network.listen.port.range", "throttle.global_down.max_rate"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not a setting", want)
		}
	}
	for _, n := range names {
		if strings.HasPrefix(n, "d.") || strings.HasPrefix(n, "choke_group.") || !slices.IsSorted(names) {
			t.Errorf("%s is a setting, or the settings are not in order", n)
		}
	}
}

// Settings are listed by name with what each is set to, narrowed by part of a name and a page at a time.
func TestSettingListSaysWhatEachSettingIs(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	for _, n := range settingNames() {
		if strings.Contains(n, "max_peers") {
			rt.Answer(n, len(n))
		}
	}

	got := s.Call(t, "setting_list", map[string]any{"name": "max_peers", "limit": 2})
	rows := acctest.Rows(t, got["settings"], "settings")
	if len(rows) != 2 || rows[0]["name"] != "throttle.max_peers.normal" || rows[0]["value"] != float64(len("throttle.max_peers.normal")) || got["total"] != float64(2) {
		t.Errorf("setting_list = %v", got)
	}

	rt.Refuse("throttle.max_peers.seed", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "setting_list", map[string]any{"name": "max_peers"}); !strings.Contains(msg, "unread") {
		t.Errorf("a setting that could not be read = %q", msg)
	}

	// a setting an older rTorrent does not have is left out of the list and its count, and is not one to set
	rt.Without("throttle.max_peers.seed")
	got = s.Call(t, "setting_list", map[string]any{"name": "max_peers"})
	if rows := acctest.Rows(t, got["settings"], "settings"); len(rows) != 1 || rows[0]["name"] != "throttle.max_peers.normal" || got["total"] != float64(1) {
		t.Errorf("setting_list on an older rTorrent = %v", got)
	}
	if msg := s.CallErr(t, "setting_set", map[string]any{"name": "throttle.max_peers.seed", "value": 5}); !strings.Contains(msg, `this rTorrent has no setting "throttle.max_peers.seed"`) {
		t.Errorf("setting what an older rTorrent does not have = %q", msg)
	}
}

// A setting is set as the kind of value it holds, and the answer gives what it was and what rTorrent says it is after.
func TestSettingSetChangesASettingAndSaysWhatItWas(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	values := map[string]any{"throttle.max_peers.normal": 100, "directory.default": "/data"}
	for name := range values {
		rt.Handle(name, func([]any) (any, error) { return values[name], nil })
		rt.Handle(name+".set", func(params []any) (any, error) { values[name] = params[1]; return 0, nil })
	}

	sent, got := sends(t, rt, s, "setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": "77"})
	if strings.Join(sent, "; ") != "throttle.max_peers.normal.set  77" || got["before"] != float64(100) || got["after"] != float64(77) {
		t.Errorf("setting a number sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "setting_set", map[string]any{"name": "directory.default", "value": "/data/films", "dry_run": true}); len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would set directory.default to /data/films" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "setting_set", map[string]any{"name": "directory.default", "value": "/data"}); len(sent) > 0 || !strings.Contains(acctest.Str(got["note"]), "directory.default is /data already") {
		t.Errorf("setting what is set already sent %v and answered %v", sent, got)
	}

	for want, args := range map[string]map[string]any{
		`rTorrent has no setting "d.name"`:                         {"name": "d.name", "value": "x"},
		"throttle.max_peers.normal: it holds a number, and \"lots": {"name": "throttle.max_peers.normal", "value": "lots"},
	} {
		if msg := s.CallErr(t, "setting_set", args); !strings.Contains(msg, want) {
			t.Errorf("setting_set %v = %q, want %q", args, msg, want)
		}
	}
	rt.Refuse("directory.default.set", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "setting_set", map[string]any{"name": "directory.default", "value": "/x"}); !strings.Contains(msg, "directory.default was not set") {
		t.Errorf("a setting refused = %q", msg)
	}
	rt.Handle("throttle.max_peers.normal.set", func([]any) (any, error) {
		rt.Refuse("throttle.max_peers.normal", &rtorrenttest.Fault{Code: -500, Message: "gone"})

		return 0, nil
	})
	if msg := s.CallErr(t, "setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": 5}); !strings.Contains(msg, "was set, and could not be read back") {
		t.Errorf("a setting not read back = %q", msg)
	}
	if msg := s.CallErr(t, "setting_set", map[string]any{"name": "throttle.max_peers.normal", "value": 6}); !strings.Contains(msg, "gone") {
		t.Errorf("a setting that could not be read = %q", msg)
	}
}

// A value is sent as the kind the setting holds: a number for a number, text for text, and what cannot be one is refused.
func TestASettingsValueIsSentAsTheKindItHolds(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		given, now, want any
	}{
		{float64(5), float64(1), int64(5)},
		{true, float64(1), int64(1)},
		{false, float64(1), int64(0)},
		{" 12 ", float64(1), int64(12)},
		{json.Number("7"), float64(1), int64(7)},
		{"text", "was", "text"},
		{float64(2), "was", "2"},
		{true, "was", "true"},
	} {
		if got, err := valueLike(c.given, c.now); err != nil || got != c.want {
			t.Errorf("valueLike(%#v, %#v) = %#v, %v, want %#v", c.given, c.now, got, err, c.want)
		}
	}
	for _, c := range []struct{ given, now any }{{1.5, float64(1)}, {"x", float64(1)}, {[]any{1}, float64(1)}, {nil, "was"}} {
		if got, err := valueLike(c.given, c.now); err == nil {
			t.Errorf("valueLike(%#v, %#v) = %#v, want it refused", c.given, c.now, got)
		}
	}
}

// A limit is set on all of rTorrent in bytes, or on a named throttle in whole KB rounded up, so that a small limit never comes out as none.
func TestThrottleSetLimitsAllOfRTorrentOrANamedThrottle(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	for _, m := range []string{"throttle.global_down.max_rate.set", "throttle.global_up.max_rate.set", "throttle.down", "throttle.up"} {
		rt.Answer(m, 0)
	}

	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"down": 1 << 20, "up": 0}, "throttle.global_down.max_rate.set  1048576; throttle.global_up.max_rate.set  0"},
		{map[string]any{"name": "slow", "up": 1000}, "throttle.up  slow 1"},
		{map[string]any{"name": "slow", "down": 2048}, "throttle.down  slow 2"},
		{map[string]any{"down": 5, "dry_run": true}, ""},
	} {
		if sent, _ := sends(t, rt, s, "throttle_set", c.args); strings.Join(sent, "; ") != c.want {
			t.Errorf("throttle_set %v sent %v, want %s", c.args, sent, c.want)
		}
	}
	if _, got := sends(t, rt, s, "throttle_set", map[string]any{"name": "slow", "down": 0, "up": 1536}); strings.Join(acctest.Strs(t, got["changes"], "changes"), "; ") != "limited the throttle slow down to no limit; limited the throttle slow up to 1.5 KiB a second" {
		t.Errorf("throttle_set said %v", got)
	}

	for want, args := range map[string]map[string]any{"give down, up or both": {"name": "slow"}, "a limit is 0 for none": {"up": -1}} {
		if msg := s.CallErr(t, "throttle_set", args); !strings.Contains(msg, want) {
			t.Errorf("throttle_set %v = %q, want %q", args, msg, want)
		}
	}
	rt.Refuse("throttle.down", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "throttle_set", map[string]any{"name": "slow", "down": 1}); !strings.Contains(msg, "the throttle slow down was not limited") {
		t.Errorf("a limit refused = %q", msg)
	}
}

// Views are listed with how many downloads each holds, and a view is made once, with a filter when one is given.
func TestViewsAreListedAndMade(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("view.list", []string{"main", "films"})
	rt.Handle("view.size", func(params []any) (any, error) { return len(fmt.Sprint(params[1])), nil })
	for _, m := range []string{"view.add", "view.persistent", "view.filter", "view.filter_all"} {
		rt.Answer(m, 0)
	}

	rows := acctest.Rows(t, s.Call(t, "view_list", nil)["views"], "views")
	if len(rows) != 2 || rows[1]["name"] != "films" || rows[1]["downloads"] != float64(5) {
		t.Errorf("view_list = %v", rows)
	}

	if sent, _ := sends(t, rt, s, "view_add", map[string]any{"name": "music"}); strings.Join(sent, "; ") != "view.add  music; view.persistent  music; view.filter_all  music" {
		t.Errorf("view_add sent %v", sent)
	}
	if sent, got := sends(t, rt, s, "view_add", map[string]any{"name": "done", "filter": "d.complete="}); strings.Join(sent, "; ") != "view.add  done; view.filter  done d.complete=; view.filter_all  done" || len(acctest.Strs(t, got["changes"], "changes")) != 2 {
		t.Errorf("view_add with a filter sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "view_add", map[string]any{"name": "films"}); len(sent) > 0 || !strings.Contains(acctest.Str(got["note"]), "has a view films already") {
		t.Errorf("making a view rTorrent has sent %v and answered %v", sent, got)
	}
	if sent, _ := sends(t, rt, s, "view_add", map[string]any{"name": "music", "dry_run": true}); len(sent) > 0 {
		t.Errorf("a dry run sent %v", sent)
	}
	for _, bad := range []string{"", "two words", "a,b"} {
		if msg := s.CallErr(t, "view_add", map[string]any{"name": bad}); !strings.Contains(msg, "is not a view's name") {
			t.Errorf("view_add %q = %q", bad, msg)
		}
	}

	rt.Refuse("view.filter", &rtorrenttest.Fault{Code: -500, Message: "bad filter"})
	if msg := s.CallErr(t, "view_add", map[string]any{"name": "x", "filter": "nonsense"}); !strings.Contains(msg, "the view x was not made as asked: view.filter: bad filter") {
		t.Errorf("a filter refused = %q", msg)
	}
	rt.Refuse("view.size", &rtorrenttest.Fault{Code: -500, Message: "unsized"})
	if msg := s.CallErr(t, "view_list", nil); !strings.Contains(msg, "unsized") {
		t.Errorf("a view that could not be counted = %q", msg)
	}
	rt.Refuse("view.list", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	for tool, args := range map[string]map[string]any{"view_list": nil, "view_add": {"name": "y"}} {
		if msg := s.CallErr(t, tool, args); !strings.Contains(msg, "unlisted") {
			t.Errorf("%s with views that could not be listed = %q", tool, msg)
		}
	}
}

// The session is saved where rTorrent keeps it, and an rTorrent that keeps none is told so.
func TestSessionSaveSavesWhereRTorrentKeepsIt(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("session.path", "/session/")
	rt.Answer("session.save", 0)

	if sent, got := sends(t, rt, s, "session_save", nil); strings.Join(sent, "; ") != "session.save " || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "saved every download's state to /session/" {
		t.Errorf("session_save sent %v and answered %v", sent, got)
	}
	if sent, _ := sends(t, rt, s, "session_save", map[string]any{"dry_run": true}); len(sent) > 0 {
		t.Errorf("a dry run sent %v", sent)
	}
	rt.Refuse("session.save", &rtorrenttest.Fault{Code: -500, Message: "full"})
	if msg := s.CallErr(t, "session_save", nil); !strings.Contains(msg, "the session was not saved: session.save: full") {
		t.Errorf("a save refused = %q", msg)
	}
	rt.Answer("session.path", "")
	if msg := s.CallErr(t, "session_save", nil); !strings.Contains(msg, "rTorrent keeps no session") {
		t.Errorf("an rTorrent with no session = %q", msg)
	}
	rt.Refuse("session.path", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "session_save", nil); !strings.Contains(msg, "unread") {
		t.Errorf("a session folder that could not be read = %q", msg)
	}
}

// Encryption is set as the words it is read as, each its own argument, and DHT's mode is read from DHT's statistics.
func TestSettingsReadTheirOwnWayAreSetAsTheyAreRead(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("protocol.encryption", "handshake_allow,stream_allow")
	rt.Answer("protocol.encryption.set", 0)
	rt.Answer("dht.statistics", "not a record")

	if sent, got := sends(t, rt, s, "setting_set", map[string]any{"name": "protocol.encryption", "value": "handshake_require , stream_require"}); !slices.Contains(sent, "protocol.encryption.set  handshake_require stream_require") || got["before"] != "handshake_allow,stream_allow" {
		t.Errorf("setting encryption sent %v and answered %v", sent, got)
	}
	rows := acctest.Rows(t, s.Call(t, "setting_list", map[string]any{"name": "dht.mode"})["settings"], "settings")
	if len(rows) != 1 || rows[0]["value"] != nil {
		t.Errorf("DHT's mode from statistics that are no record = %v", rows)
	}
}

// The ratio's limits are set as rTorrent keeps them, in hundredths, and turned on and off; what cannot be is refused before rTorrent is asked.
func TestRatioSetSetsTheLimitsAsRTorrentKeepsThem(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	for name, v := range map[string]any{"group.seeding.ratio.min": 200, "group.seeding.ratio.max": 300, "group.seeding.ratio.upload": 20 << 20, "group.seeding.view": "seeding"} {
		rt.Answer(name, v)
	}
	for _, name := range []string{"group.seeding.ratio.min.set", "group.seeding.ratio.max.set", "group.seeding.ratio.upload.set", "group.seeding.ratio.enable", "group.seeding.ratio.disable"} {
		rt.Answer(name, 0)
	}
	rt.Answer("view.list", []string{"main", "seeding"})

	sent, got := sends(t, rt, s, "ratio_set", map[string]any{"min_ratio": 1.5, "min_upload_bytes": 0, "stop": false})
	if strings.Join(sent, "; ") != "group.seeding.ratio.min.set  150; group.seeding.ratio.upload.set  0; group.seeding.ratio.disable " || got["min_ratio"] != 1.5 || got["max_ratio"] != float64(3) {
		t.Errorf("ratio_set sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "ratio_set", map[string]any{"min_ratio": 2, "max_ratio": 3}); len(sent) != 0 || !strings.Contains(acctest.Str(got["note"]), "as given already") {
		t.Errorf("ratio_set as it is sent %v and answered %v", sent, got)
	}

	for want, args := range map[string]map[string]any{
		"give stop, min_ratio":         nil,
		"max_ratio is -1":              {"max_ratio": -1},
		"min_upload_bytes is -1":       {"min_upload_bytes": -1},
		`rTorrent has no view "never"`: {"view": "never"},
	} {
		if msg := s.CallErr(t, "ratio_set", args); !strings.Contains(msg, want) {
			t.Errorf("ratio_set %v = %q, want %q", args, msg, want)
		}
	}

	rt.Refuse("group.seeding.ratio.enable", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "ratio_set", map[string]any{"stop": true}); !strings.Contains(msg, "the ratio was not set as asked") {
		t.Errorf("ratio_set refused = %q", msg)
	}
	rt.Refuse("view.list", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "ratio_set", map[string]any{"view": "seeding"}); !strings.Contains(msg, "unread") {
		t.Errorf("ratio_set with the views unread = %q", msg)
	}
	rt.Refuse("group.seeding.view", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "ratio_set", map[string]any{"stop": true}); !strings.Contains(msg, "unread") {
		t.Errorf("ratio_set with the limits unread = %q", msg)
	}
}
