package tools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// A tracker is added after those a download has, to each that lacks it, and an address that is no tracker's is refused.
func TestTrackerAddAddsATrackerToEachDownloadThatLacksIt(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", nil))
	rt.Add(made(hashB, "bravo", nil))

	const added = "udp://other.example.net:6969/announce"
	sent, got := sends(t, rt, s, "tracker_add", map[string]any{"hashes": []string{hashA}, "url": added, "dry_run": true})
	if len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would add the tracker to alpha ("+hashA+")" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
	sent, got = sends(t, rt, s, "tracker_add", map[string]any{"hashes": []string{hashA, hashB}, "url": "https://tracker.example.net/announce"})
	if len(sent) > 0 || !strings.Contains(acctest.Str(got["note"]), "bravo ("+hashB+") has the tracker already") {
		t.Errorf("adding a tracker each has sent %v and answered %v", sent, got)
	}
	if sent, _ := sends(t, rt, s, "tracker_add", map[string]any{"hashes": []string{hashA, hashB}, "url": added}); strings.Join(sent, "; ") != "d.tracker.insert "+hashA+" 1 "+added+"; d.tracker.insert "+hashB+" 1 "+added {
		t.Errorf("adding a tracker sent %v", sent)
	}

	for _, bad := range []string{"ftp://tracker.example.net/announce", "announce", "http://"} {
		if msg := s.CallErr(t, "tracker_add", map[string]any{"hashes": []string{hashA}, "url": bad}); !strings.Contains(msg, "is not a tracker's address") {
			t.Errorf("tracker_add of %s = %q", bad, msg)
		}
	}
	if msg := s.CallErr(t, "tracker_add", map[string]any{"hashes": []string{hashC}, "url": added}); !strings.Contains(msg, "rTorrent holds no download") {
		t.Errorf("a download rTorrent does not hold = %q", msg)
	}
	rt.Refuse("d.tracker.insert", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "tracker_add", map[string]any{"hashes": []string{hashA}, "url": "http://third.example.net/announce"}); !strings.Contains(msg, "the tracker was not added to alpha") {
		t.Errorf("a tracker refused = %q", msg)
	}
	rt.Refuse("t.multicall", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "tracker_add", map[string]any{"hashes": []string{hashA}, "url": added}); !strings.Contains(msg, "unlisted") {
		t.Errorf("trackers that could not be listed = %q", msg)
	}
}

// A tracker is turned off or on by its place or its address, and named in the answer by its host alone, as the rest of a private tracker's address
// is a key of the caller's.
func TestTrackerEditTurnsATrackerOffAndOn(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	d := made(hashA, "alpha", nil)
	d.Trackers[0]["t.url"] = "https://tracker.example.net/announce/secretkey"
	rt.Add(d)

	sent, got := sends(t, rt, s, "tracker_edit", map[string]any{"hash": hashA, "index": 0, "enabled": false})
	if strings.Join(sent, "; ") != "t.is_enabled.set "+hashA+":t0 0" || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "turned the tracker 0, at tracker.example.net, off" {
		t.Errorf("turning a tracker off sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "tracker_edit", map[string]any{"hash": hashA, "index": 0, "enabled": false}); len(sent) > 0 || !strings.Contains(acctest.Str(got["note"]), "is off already") {
		t.Errorf("turning off a tracker that is off sent %v and answered %v", sent, got)
	}
	if sent, _ := sends(t, rt, s, "tracker_edit", map[string]any{"hash": strings.ToLower(hashA), "url": "https://tracker.example.net/announce/secretkey", "enabled": true, "dry_run": true}); len(sent) > 0 {
		t.Errorf("a dry run sent %v", sent)
	}
	if sent, _ := sends(t, rt, s, "tracker_edit", map[string]any{"hash": hashA, "url": "https://tracker.example.net/announce/secretkey", "enabled": true}); strings.Join(sent, "; ") != "t.is_enabled.set "+hashA+":t0 1" {
		t.Errorf("turning a tracker on by its address sent %v", sent)
	}

	for want, args := range map[string]map[string]any{
		"the download has no tracker 1: it has 1, from 0": {"hash": hashA, "index": 1, "enabled": true},
		"no tracker was named":                            {"hash": hashA, "enabled": true},
		"the download has no tracker at that address":     {"hash": hashA, "url": "https://other.example.net/announce", "enabled": true},
		"rTorrent holds no download " + hashB:             {"hash": hashB, "index": 0, "enabled": true},
	} {
		if msg := s.CallErr(t, "tracker_edit", args); !strings.Contains(msg, want) || strings.Contains(msg, "secretkey") {
			t.Errorf("tracker_edit %v = %q, want %q", args, msg, want)
		}
	}
	rt.Refuse("t.is_enabled.set", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "tracker_edit", map[string]any{"hash": hashA, "index": 0, "enabled": false}); !strings.Contains(msg, "the tracker 0 was not turned off") {
		t.Errorf("a change refused = %q", msg)
	}
	rt.Refuse("t.multicall", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "tracker_edit", map[string]any{"hash": hashA, "index": 0, "enabled": false}); !strings.Contains(msg, "unlisted") {
		t.Errorf("trackers that could not be listed = %q", msg)
	}
	if trackerAt("::") != "with no address" {
		t.Errorf("a tracker with no address is named %q", trackerAt("::"))
	}
}

// A peer is added to a download by its address, and one connected to is disconnected, snubbed or banned by its id.
func TestPeersAreAddedAndActedOn(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("add_peer", 0)
	rt.Add(made(hashA, "alpha", nil))
	peer := hashA + ":p2D6C74"

	if sent, _ := sends(t, rt, s, "peer_add", map[string]any{"hash": hashA, "address": "192.0.2.9:51413"}); strings.Join(sent, "; ") != "add_peer "+hashA+" 192.0.2.9:51413" {
		t.Errorf("peer_add sent %v", sent)
	}
	if sent, _ := sends(t, rt, s, "peer_add", map[string]any{"hash": hashA, "address": "192.0.2.9:51413", "dry_run": true}); len(sent) > 0 {
		t.Errorf("a dry run sent %v", sent)
	}

	for action, want := range map[string]string{
		"disconnect": "p.disconnect " + peer,
		"snub":       "p.snubbed.set " + peer + " 1",
		"unsnub":     "p.snubbed.set " + peer + " 0",
		"ban":        "p.banned.set " + peer + " 1; p.disconnect " + peer,
		"unban":      "p.banned.set " + peer + " 0",
	} {
		sent, got := sends(t, rt, s, "peer_edit", map[string]any{"hash": hashA, "id": "2d6c74", "action": action})
		if strings.Join(sent, "; ") != want || len(acctest.Strs(t, got["changes"], "changes")) != 1 {
			t.Errorf("peer_edit %s sent %v and answered %v, want %s", action, sent, got, want)
		}
	}
	if sent, got := sends(t, rt, s, "peer_edit", map[string]any{"hash": hashA, "id": "2D6C74", "action": "ban", "dry_run": true}); len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would ban the peer 192.0.2.7" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}

	for want, call := range map[string]struct {
		tool string
		args map[string]any
	}{
		`"nope" is not a peer's address`:            {"peer_add", map[string]any{"hash": hashA, "address": "nope"}},
		"rTorrent holds no download " + hashB:       {"peer_add", map[string]any{"hash": hashB, "address": "192.0.2.9:1"}},
		`"kick" is no action`:                       {"peer_edit", map[string]any{"hash": hashA, "id": "2D6C74", "action": "kick"}},
		"the download is connected to no peer FFFF": {"peer_edit", map[string]any{"hash": hashA, "id": "FFFF", "action": "ban"}},
		"rTorrent holds no download " + hashC:       {"peer_edit", map[string]any{"hash": hashC, "id": "2D6C74", "action": "ban"}},
	} {
		if msg := s.CallErr(t, call.tool, call.args); !strings.Contains(msg, want) {
			t.Errorf("%s %v = %q, want %q", call.tool, call.args, msg, want)
		}
	}
	rt.Refuse("add_peer", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "peer_add", map[string]any{"hash": hashA, "address": "192.0.2.9:1"}); !strings.Contains(msg, "rTorrent did not take the peer 192.0.2.9:1") {
		t.Errorf("a peer refused = %q", msg)
	}
	rt.Refuse("p.disconnect", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "peer_edit", map[string]any{"hash": hashA, "id": "2D6C74", "action": "disconnect"}); !strings.Contains(msg, "the peer 192.0.2.7: p.disconnect: no") {
		t.Errorf("an action refused = %q", msg)
	}
	rt.Refuse("p.multicall", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "peer_edit", map[string]any{"hash": hashA, "id": "2D6C74", "action": "ban"}); !strings.Contains(msg, "unlisted") {
		t.Errorf("peers that could not be listed = %q", msg)
	}
}

// The trackers are listed by host, a download counted once at each and failing there only when every tracker it asks there failed last, with the
// downloads that have none last.
func TestTrackerListCountsEachDownloadOnceAtEachHost(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	answering := map[string]any{"t.url": "https://a.example/announce?key=secret", "t.is_enabled": 1, "t.failed_counter": 0, "t.failed_time_last": 0, "t.success_time_last": 10}
	failing := map[string]any{"t.url": "https://a.example/other", "t.is_enabled": 1, "t.failed_counter": 3, "t.failed_time_last": 20, "t.success_time_last": 10}
	off := map[string]any{"t.url": "udp://b.example:80", "t.is_enabled": 0, "t.failed_counter": 9, "t.failed_time_last": 20, "t.success_time_last": 0}

	both := made(hashA, "both", map[string]any{"d.up.total": 1 << 20})
	both.Trackers = []map[string]any{answering, failing, off}
	down := made(hashB, "down", map[string]any{"d.up.total": 0})
	down.Trackers = []map[string]any{failing}
	none := made(hashC, "none", map[string]any{"d.completed_bytes": 0})
	none.Trackers = nil
	for _, d := range []rtorrenttest.Download{both, down, none} {
		rt.Add(d)
	}

	rows := acctest.Rows(t, s.Call(t, "tracker_list", nil)["trackers"], "trackers")
	said := make([]string, 0, len(rows))
	for _, r := range rows {
		said = append(said, fmt.Sprint(r["tracker"], " ", r["downloads"], " ", r["failing"], " ", r["ratio"]))
	}
	if strings.Join(said, "; ") != "a.example 2 1 0.5; b.example:80 1 0 1;  1 0 0" {
		t.Errorf("tracker_list = %v (%v)", said, rows)
	}

	rt.Refuse("d.multicall2", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	if msg := s.CallErr(t, "tracker_list", nil); !strings.Contains(msg, "busy") {
		t.Errorf("tracker_list refused = %q", msg)
	}
}
