//go:build acceptance

package tools_test

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
)

// A tracker is added to a download and turned off and on, and the download is told to ask its trackers now.
func TestTrackersAreAddedTurnedOffAndAsked(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "trackers", Size: 16 << 10}, nil)
	settles(t, hash, "seeding")
	second := "http://127.0.0.1:8000/announce?second"
	hashes := []string{hash}

	if got := suite.Call(t, "tracker_add", map[string]any{"hashes": hashes, "url": second}); changes(t, got) != "added the tracker to trackers ("+hash+")" {
		t.Errorf("tracker_add = %v", got)
	}
	if got := suite.Call(t, "tracker_add", map[string]any{"hashes": hashes, "url": second}); !strings.Contains(acctest.Str(got["note"]), "has the tracker already") {
		t.Errorf("adding a tracker the download has = %v", got)
	}
	trackers := acctest.Rows(t, suite.Call(t, "download_get", map[string]any{"hash": hash})["trackers"], "trackers")
	if len(trackers) != 2 || trackers[1]["url"] != second || trackers[1]["index"] != float64(1) {
		t.Fatalf("the trackers after one was added = %v", trackers)
	}

	if got := suite.Call(t, "tracker_edit", map[string]any{"hash": hash, "index": 1, "enabled": false}); changes(t, got) != "turned the tracker 1, at 127.0.0.1:8000, off" {
		t.Errorf("tracker_edit = %v", got)
	}
	if trackers := acctest.Rows(t, suite.Call(t, "download_get", map[string]any{"hash": hash})["trackers"], "trackers"); !acctest.IsBool(trackers[1]["enabled"], false) {
		t.Errorf("the tracker turned off = %v", trackers[1])
	}
	if got := suite.Call(t, "tracker_edit", map[string]any{"hash": hash, "url": second, "enabled": true}); !strings.HasPrefix(changes(t, got), "turned the tracker 1") {
		t.Errorf("tracker_edit by address = %v", got)
	}

	if got := suite.Call(t, "tracker_announce", map[string]any{"hashes": hashes}); changes(t, got) != "asked the trackers of trackers ("+hash+")" {
		t.Errorf("tracker_announce = %v", got)
	}
	// a tracker that has been asked has an answer to show
	eventually(t, "the trackers to answer", func() bool {
		trackers := acctest.Rows(t, suite.Call(t, "download_get", map[string]any{"hash": hash})["trackers"], "trackers")

		return acctest.NumOr0(trackers[0]["answered"]) > 0
	})
}

// A peer is added to a download by its address, and one a download is connected to is snubbed and let be again.
func TestPeersAreAddedAndActedOn(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "peers", Size: 16 << 10}, nil)
	settles(t, hash, "seeding")
	if got := suite.Call(t, "peer_add", map[string]any{"hash": hash, "address": "127.0.0.1:50001"}); changes(t, got) != "had peers ("+hash+") connect to 127.0.0.1:50001" {
		t.Errorf("peer_add = %v", got)
	}

	// the seeder is the peer the download being fetched is connected to; snubbing it only stops sending to it, which nothing here does
	id := downloads.Peer[strings.Index(downloads.Peer, ":p")+2:]
	snubbed := func() int {
		return acctest.NumOr0(suite.Call(t, "command_read", map[string]any{"command": "p.is_snubbed", "target": downloads.Peer})["answer"])
	}
	for action, want := range map[string]int{"snub": 1, "unsnub": 0} {
		if got := suite.Call(t, "peer_edit", map[string]any{"hash": downloads.Leeching.Hash, "id": strings.ToLower(id), "action": action}); len(acctest.Strs(t, got["changes"], "changes")) != 1 || snubbed() != want {
			t.Errorf("peer_edit %s = %v, and the peer is snubbed: %v", action, got, snubbed())
		}
	}
	if msg := suite.CallErr(t, "peer_edit", map[string]any{"hash": downloads.Leeching.Hash, "id": "00", "action": "ban"}); !strings.Contains(msg, "connected to no peer 00") {
		t.Errorf("a peer the download is not connected to = %q", msg)
	}
}

// trackerRow is tracker_list's row of a tracker's host.
func trackerRow(t *testing.T, host string) map[string]any {
	t.Helper()

	for _, row := range acctest.Rows(t, suite.Call(t, "tracker_list", map[string]any{"limit": 1000})["trackers"], "trackers") {
		if row["tracker"] == host {
			return row
		}
	}
	t.Fatalf("tracker_list has no %s", host)

	return nil
}

// The trackers are listed by host, a download counted once at each, with what their downloads sent and those they do not answer for.
func TestTrackersAreListedByHost(t *testing.T) {
	up := trackerRow(t, "127.0.0.1:8000")
	if acctest.NumOr0(up["downloads"]) < 4 || acctest.NumOr0(up["failing"]) != 0 || acctest.NumOr0(acctest.Object(t, up["by_state"], "by_state")["seeding"]) < 2 {
		t.Errorf("the tracker that answers = %v", up)
	}
	if down := trackerRow(t, "127.0.0.1:1"); acctest.NumOr0(down["downloads"]) != 1 || acctest.NumOr0(down["failing"]) != 1 {
		t.Errorf("the tracker that is down = %v", down)
	}

	// a second tracker at the same host counts the download there once
	hash, _ := added(t, testenv.TorrentOf{Name: "tracker-list", Size: 16 << 10}, nil)
	before := acctest.NumOr0(trackerRow(t, "127.0.0.1:8000")["downloads"])
	_ = suite.Call(t, "tracker_add", map[string]any{"hashes": []string{hash}, "url": testenv.Tracker + "?again"})
	if after := acctest.NumOr0(trackerRow(t, "127.0.0.1:8000")["downloads"]); after != before {
		t.Errorf("a download with two trackers at a host counts %d there, from %d", after, before)
	}
}

// Ranges are added to the IP filter one by one and from a blocklist file, and an address is looked up in it.
func TestTheIPFilterIsAddedToAndListed(t *testing.T) {
	if got := suite.Call(t, "ipfilter_add", map[string]any{"address": "10.99.0.0/16"}); changes(t, got) != "added 10.99.0.0/16 as unwanted" || acctest.NumOr0(got["ranges"]) < 1 {
		t.Errorf("ipfilter_add of a range = %v", got)
	}
	if _, err := env.Exec(t.Context(), "sh", "-c", `printf '# made by a test\nsome list:10.98.0.1-10.98.0.9\n' > /tmp/blocklist && chown rtorrent /tmp/blocklist`); err != nil {
		t.Fatal(err)
	}
	if got := suite.Call(t, "ipfilter_add", map[string]any{"file": "/tmp/blocklist", "kind": "preferred"}); changes(t, got) != "added every range in /tmp/blocklist as preferred" {
		t.Errorf("ipfilter_add of a file = %v", got)
	}

	for address, want := range map[string]string{"10.99.1.2": "10.99.0.0-10.99.255.255 unwanted", "10.98.0.5": "10.98.0.1-10.98.0.9 preferred", "10.97.0.1": ""} {
		rows := acctest.Rows(t, suite.Call(t, "ipfilter_list", map[string]any{"address": address})["ranges"], "ranges")
		ranges := make([]string, 0, len(rows))
		for _, r := range rows {
			ranges = append(ranges, acctest.Str(r["from"])+"-"+acctest.Str(r["to"])+" "+acctest.Str(r["kind"]))
		}
		if strings.Join(ranges, ", ") != want {
			t.Errorf("ipfilter_list of %s = %v, want %q", address, ranges, want)
		}
	}
	if all := suite.Call(t, "ipfilter_list", nil); acctest.NumOr0(all["total"]) < 2 {
		t.Errorf("ipfilter_list = %v", all)
	}
	if msg := suite.CallErr(t, "ipfilter_add", map[string]any{"file": "/tmp/no-such-blocklist"}); !strings.Contains(msg, "Could not open ip filter file") {
		t.Errorf("a blocklist that is not there = %q", msg)
	}
}
