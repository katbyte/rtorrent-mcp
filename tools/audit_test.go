package tools

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// auditMade is a made-up download with every answer the audits read: seeding, started just now, its tracker answering, plenty of room, and those in
// over changed.
func auditMade(n int, name string, over map[string]any) rtorrenttest.Download {
	nowSeconds := time.Now().Unix()
	fields := map[string]any{"d.hashing_failed": 0, "d.is_meta": 0, "d.free_diskspace": 100 << 30, "d.left_bytes": 0, "d.state_changed": nowSeconds, "d.load_date": nowSeconds, "d.timestamp.started": nowSeconds}
	maps.Copy(fields, over)
	d := made(fmt.Sprintf("%040X", n), name, fields)
	d.Trackers[0]["t.failed_time_last"] = 0

	return d
}

// found is what an audit answered, as each finding's severity, check and name.
func found(t *testing.T, s *acctest.Suite, tool string, args map[string]any) (checks []string, got map[string]any) {
	t.Helper()

	got = s.Call(t, tool, args)
	rows := acctest.Rows(t, got["findings"], "findings")
	checks = make([]string, 0, len(rows))
	for _, f := range rows {
		checks = append(checks, acctest.Str(f["severity"])+" "+acctest.Str(f["check"])+" "+acctest.Str(f["name"]))
	}

	return checks, got
}

// audit_downloads finds each way a download cannot get on, the gravest first, and nothing in one that is getting on.
func TestAuditDownloadsFindsDownloadsThatCannotGetOn(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("session.path", "")
	fetching := map[string]any{"d.complete": 0, "d.left_bytes": 1 << 20}
	with := func(extra map[string]any) map[string]any {
		out := maps.Clone(fetching)
		maps.Copy(out, extra)

		return out
	}
	for _, d := range []rtorrenttest.Download{
		auditMade(1, "fine", nil),
		auditMade(2, "fetching", with(map[string]any{"d.down.rate": 4096})),
		auditMade(3, "failed", map[string]any{"d.hashing_failed": 1, "d.message": "Hash check I/O error at chunk 0: Permission denied"}),
		auditMade(4, "missing", with(map[string]any{"d.state": 0, "d.is_active": 0, "d.message": "Download registered as completed, but hash check returned unfinished chunks."})),
		auditMade(5, "tracker", map[string]any{"d.message": "Tracker: [Could not connect to server]"}),
		auditMade(6, "paused", with(map[string]any{"d.is_active": 0})),
		auditMade(7, "stuck", with(map[string]any{"d.peers_connected": 0})),
		auditMade(8, "magnet", with(map[string]any{"d.peers_connected": 0, "d.is_meta": 1})),
		auditMade(9, "partial", with(map[string]any{"d.peers_complete": 0})),
		auditMade(10, "checking", with(map[string]any{"d.peers_connected": 0, "d.hashing": 1})),
	} {
		rt.Add(d)
	}

	got, out := found(t, s, "audit_downloads", nil)
	want := "critical check_failed failed; critical data_error missing; warning nothing_to_fetch_from magnet; warning nothing_to_fetch_from stuck; notice stopped_part_way missing; notice no_whole_copy partial; notice paused_part_way paused"
	if strings.Join(got, "; ") != want || out["checked"] != float64(10) || acctest.Object(t, out["by_check"], "by_check")["nothing_to_fetch_from"] != float64(2) {
		t.Errorf("audit_downloads found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if f["name"] == "magnet" && !strings.Contains(acctest.Str(f["detail"]), "a magnet link whose torrent has not come") || strings.Contains(acctest.Str(f["detail"]), "..") {
			t.Errorf("a magnet link with no peers is said as %v", f)
		}
	}
	if _, out := found(t, s, "audit_downloads", map[string]any{"limit": 2}); out["next_offset"] != float64(2) || acctest.Object(t, out["by_check"], "by_check")["data_error"] != float64(1) {
		t.Errorf("a page of two findings = %v", out)
	}
}

// audit_trackers finds the started downloads their trackers do not serve: no longer known, every one failing now, or none to ask.
func TestAuditTrackersFindsDownloadsTheirTrackersDoNotServe(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	tracker := func(n int, name string, over, tr map[string]any) rtorrenttest.Download {
		d := auditMade(n, name, over)
		maps.Copy(d.Trackers[0], tr)

		return d
	}
	failing := map[string]any{"t.failed_counter": 3, "t.failed_time_last": 1797994200, "t.error_message": "Could not connect to server"}
	rt.Add(tracker(1, "fine", nil, nil))
	rt.Add(tracker(2, "removed", nil, map[string]any{"t.failed_counter": 1, "t.failed_time_last": 1797994200, "t.error_message": `v4 : Failure reason "Unregistered torrent"`, "t.url": "https://tracker.example.net/announce/secretkey"}))
	rt.Add(tracker(3, "said", map[string]any{"d.message": "Tracker: [Torrent not registered with this tracker]"}, nil))
	rt.Add(tracker(4, "private", map[string]any{"d.is_private": 1}, map[string]any{"t.is_enabled": 0}))
	rt.Add(tracker(5, "public", nil, map[string]any{"t.is_enabled": 0}))
	rt.Add(tracker(6, "down", map[string]any{"d.message": "Tracker: [Could not connect to server]"}, failing))
	rt.Add(tracker(7, "recovered", nil, map[string]any{"t.failed_counter": 1, "t.failed_time_last": 1797994000}))
	rt.Add(tracker(8, "stopped", map[string]any{"d.state": 0}, failing))

	got, out := found(t, s, "audit_trackers", nil)
	want := "critical unregistered removed; critical unregistered said; warning trackers_failing down; warning no_tracker private; notice no_tracker public"
	if strings.Join(got, "; ") != want || out["checked"] != float64(7) {
		t.Errorf("audit_trackers found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if detail := acctest.Str(f["detail"]); strings.Contains(detail, "secretkey") || f["name"] == "removed" && !strings.Contains(detail, "its tracker at tracker.example.net says") {
			t.Errorf("a finding says %q", detail)
		}
	}

	// an older rTorrent has no command for what a tracker last said: the audit goes by the rest, and asks for it once only
	rt.Without("t.error_message")
	from := ran(rt, "t.multicall")
	for range 2 {
		got, _ := found(t, s, "audit_trackers", nil)
		if want := "critical unregistered said; warning trackers_failing down; warning no_tracker private; warning trackers_failing removed; notice no_tracker public"; strings.Join(got, "; ") != want {
			t.Errorf("audit_trackers on an older rTorrent found\n%s\nwant\n%s", strings.Join(got, "; "), want)
		}
	}
	if n := ran(rt, "t.multicall") - from; n != 21 {
		t.Errorf("the trackers of 7 downloads were asked %d times over two audits, want 21: once with what rTorrent lacks, then twice without", n)
	}

	rt.Refuse("t.multicall", rtorrenttest.ErrNotFound)
	if got, _ := found(t, s, "audit_trackers", nil); len(got) != 0 {
		t.Errorf("downloads gone before their trackers were read gave %v, want nothing", got)
	}
	rt.Refuse("t.multicall", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	if msg := s.CallErr(t, "audit_trackers", nil); !strings.Contains(msg, "busy") {
		t.Errorf("trackers that could not be read = %q", msg)
	}
}

// audit_space finds a download that will not fit, downloads that will not fit together, and little room left, by each disk's free space.
func TestAuditSpaceFindsWhereDownloadsWillNotFit(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	const gib = 1 << 30
	fetching := func(n int, name string, left, free int64) rtorrenttest.Download {
		return auditMade(n, name, map[string]any{"d.complete": 0, "d.left_bytes": left, "d.free_diskspace": free, "d.directory": "/disk" + strconv.FormatInt(free/gib, 10)})
	}
	rt.Add(fetching(1, "big one", 60*gib, 100*gib))
	rt.Add(fetching(2, "big two", 60*gib, 100*gib-(1<<20)))
	rt.Add(auditMade(3, "seeding", map[string]any{"d.free_diskspace": gib / 2, "d.directory": "/small"}))
	rt.Add(fetching(4, "too big", gib, gib/2))
	rt.Add(auditMade(5, "closed", map[string]any{"d.free_diskspace": 0, "d.state": 0}))
	rt.Add(auditMade(6, "stopped", map[string]any{"d.free_diskspace": 10 * gib, "d.state": 0, "d.complete": 0, "d.left_bytes": 20 * gib, "d.directory": "/other"}))

	got, out := found(t, s, "audit_space", nil)
	want := "critical will_not_fit too big; warning low_space /disk0; warning fetching_will_not_fit /disk99"
	if strings.Join(got, "; ") != want || out["checked"] != float64(5) {
		t.Errorf("audit_space found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	if got, _ := found(t, s, "audit_space", map[string]any{"min_free_bytes": 50 * gib}); !strings.Contains(strings.Join(got, "; "), "warning low_space /other") {
		t.Errorf("audit_space with 50 GiB the least to be content with found %v", got)
	}
}

// audit_all runs every audit, names the one behind each finding, and counts each audit's findings by severity. An audit that cannot run is named
// with why, and hides none of the others; only when none can run is that an error.
func TestAuditAllRunsEveryAuditAndCountsWhatEachFound(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	healthy(rt)
	shellAnswers(rt, func([]string) string { return "folder\t/data/fine\nfolder\t/data/removed\n\nrc=0" })
	rt.Add(auditMade(1, "fine", nil))
	rt.Add(auditMade(2, "removed", map[string]any{"d.message": "Tracker: [Unregistered torrent]", "d.is_active": 0, "d.complete": 0, "d.left_bytes": 1 << 20, "d.free_diskspace": 1 << 19}))

	got, out := found(t, s, "audit_all", nil)
	want := "critical unregistered removed; critical will_not_fit removed; warning low_space /data/removed; notice paused_part_way removed"
	if strings.Join(got, "; ") != want || out["critical"] != float64(2) || out["warning"] != float64(1) || out["notice"] != float64(1) || out["checked"] != float64(2) || out["failed"] != nil {
		t.Errorf("audit_all found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	audits := acctest.Rows(t, out["audits"], "audits")
	if len(audits) != 8 || audits[0]["audit"] != "audit_downloads" || audits[5]["audit"] != "audit_orphans" || audits[7]["audit"] != "audit_settings" || audits[0]["notice"] != float64(1) || audits[1]["critical"] != float64(1) || audits[2]["warning"] != float64(1) || audits[2]["critical"] != float64(1) || audits[5]["checked"] != float64(2) {
		t.Errorf("audit_all counted %v", audits)
	}
	if f := acctest.Rows(t, out["findings"], "findings"); f[0]["audit"] != "audit_trackers" || f[0]["hash"] != fmt.Sprintf("%040X", 2) {
		t.Errorf("the gravest finding is %v", f[0])
	}

	// one audit that cannot run is named, and the rest answer as they did
	rt.Refuse("t.multicall", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	got, out = found(t, s, "audit_all", nil)
	audits = acctest.Rows(t, out["audits"], "audits")
	if failed := acctest.Strs(t, out["failed"], "failed"); strings.Join(failed, " ") != "audit_trackers" || !strings.Contains(acctest.Str(audits[1]["error"]), "busy") || audits[0]["error"] != nil {
		t.Errorf("audit_all with one audit that cannot run says %v failed (%v)", failed, audits)
	}
	if want := "critical will_not_fit removed; warning low_space /data/removed; notice paused_part_way removed"; strings.Join(got, "; ") != want || out["critical"] != float64(1) {
		t.Errorf("audit_all with one audit that cannot run found\n%s\nwant\n%s", strings.Join(got, "; "), want)
	}

	rt.Refuse("d.multicall2", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	for _, tool := range []string{"audit_downloads", "audit_trackers", "audit_space", "audit_seeding", "audit_paths", "audit_orphans", "audit_duplicates"} {
		if msg := s.CallErr(t, tool, nil); !strings.Contains(msg, "busy") {
			t.Errorf("%s with downloads that could not be listed = %q", tool, msg)
		}
	}
	_, out = found(t, s, "audit_all", nil)
	if failed := acctest.Strs(t, out["failed"], "failed"); len(failed) != 7 || len(acctest.Rows(t, out["findings"], "findings")) != 0 {
		t.Errorf("audit_all with downloads that could not be listed says %v failed (%v)", failed, out)
	}
	rt.Refuse("session.path", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	if msg := s.CallErr(t, "audit_all", nil); !strings.Contains(msg, "audit_settings: ") || !strings.Contains(msg, "busy") {
		t.Errorf("audit_all with no audit that can run = %q", msg)
	}
}

// audit_downloads finds a download started long ago with nothing coming in, saying for how long and why, and a magnet link whose torrent never
// came, by the name its link gives; stuck_days moves how long is long.
func TestAuditDownloadsFindsWhatHasBeenStuckForLong(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	runsShell(t, rt)
	session := t.TempDir()
	rt.Answer("session.path", session)
	longAgoSec := time.Now().Add(-30*24*time.Hour - time.Hour).Unix()
	part := func(extra map[string]any) map[string]any {
		out := map[string]any{"d.complete": 0, "d.left_bytes": 3 << 18, "d.completed_bytes": 1 << 18, "d.state_changed": longAgoSec}
		maps.Copy(out, extra)

		return out
	}
	magnet := func(n int, since int64) rtorrenttest.Download {
		hash := fmt.Sprintf("%040X", n)

		return auditMade(n, hash+".meta", part(map[string]any{"d.is_meta": 1, "d.size_bytes": 1, "d.completed_bytes": 0, "d.peers_connected": 0, "d.state_changed": since}))
	}
	magnetFile(t, session, fmt.Sprintf("%040X", 6), "magnet:?xt=urn:btih:6&dn=A.Show.S01E02.720p")
	for _, d := range []rtorrenttest.Download{
		auditMade(1, "alone", part(map[string]any{"d.peers_connected": 0})),
		auditMade(2, "partial", part(map[string]any{"d.peers_complete": 0})),
		auditMade(3, "seeded", part(nil)),
		auditMade(4, "coming in", part(map[string]any{"d.down.rate": 4096})),
		auditMade(5, "started long ago", part(map[string]any{"d.state_changed": 0, "d.timestamp.started": longAgoSec})),
		magnet(6, longAgoSec),
		magnet(7, longAgoSec),
		magnet(8, time.Now().Unix()),
		// a magnet link's times are moved when rTorrent restarts, all but when it was first started; and one with peers has no torrent all the same
		auditMade(10, fmt.Sprintf("%040X", 10)+".meta", part(map[string]any{"d.is_meta": 1, "d.size_bytes": 1, "d.completed_bytes": 0, "d.state_changed": time.Now().Unix(), "d.load_date": time.Now().Unix(), "d.timestamp.started": longAgoSec})),
		auditMade(11, fmt.Sprintf("%040X", 11)+".meta", part(map[string]any{"d.is_meta": 1, "d.size_bytes": 1, "d.completed_bytes": 0, "d.state_changed": time.Now().Unix()})),
		auditMade(9, "never begun", map[string]any{"d.state": 0, "d.complete": 0, "d.left_bytes": 1 << 20, "d.completed_bytes": 0}),
	} {
		rt.Add(d)
	}

	got, out := found(t, s, "audit_downloads", nil)
	want := "warning magnet_stuck " + fmt.Sprintf("%040X", 7) + ".meta; warning nothing_to_fetch_from " + fmt.Sprintf("%040X", 8) + ".meta; warning magnet_stuck " + fmt.Sprintf("%040X", 10) + ".meta; warning magnet_stuck A.Show.S01E02.720p; warning stuck_part_way alone; warning stuck_part_way partial; warning stuck_part_way seeded; warning stuck_part_way started long ago; notice magnet_waiting " + fmt.Sprintf("%040X", 11) + ".meta; notice stopped_part_way never begun"
	if strings.Join(got, "; ") != want {
		t.Errorf("audit_downloads found\n%s\nwant\n%s", strings.Join(got, "; "), want)
	}
	for name, said := range map[string]string{
		"alone":                           "has been started for 30 days, since 20",
		"partial":                         "with 25% of it here and nothing coming in, and none of the 2 peers connected has all of it",
		"seeded":                          "though 2 peers are connected. It may never finish: add another copy of it that has peers first, then download_remove",
		"A.Show.S01E02.720p":              `has not come in 30 days, since 20`,
		fmt.Sprintf("%040X", 7) + ".meta": "its link gives it no name to search for",
		"never begun":                     "is stopped with none of it fetched yet",
	} {
		for _, f := range acctest.Rows(t, out["findings"], "findings") {
			if f["name"] == name && !strings.Contains(acctest.Str(f["detail"]), said) {
				t.Errorf("%s is said as %q, want it to say %q", name, f["detail"], said)
			}
		}
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if f["name"] == "A.Show.S01E02.720p" && !strings.Contains(acctest.Str(f["detail"]), `search for "A.Show.S01E02.720p" where you find torrents`) {
			t.Errorf("a magnet with a name is said as %q", f["detail"])
		}
	}

	got, _ = found(t, s, "audit_downloads", map[string]any{"stuck_days": 60})
	if strings.Contains(strings.Join(got, "; "), "stuck") || !strings.Contains(strings.Join(got, "; "), "warning nothing_to_fetch_from alone") || !strings.Contains(strings.Join(got, "; "), "notice no_whole_copy partial") {
		t.Errorf("audit_downloads with 60 days before a download is stuck found %v", got)
	}
	if msg := s.CallErr(t, "audit_downloads", map[string]any{"stuck_days": -1}); !strings.Contains(msg, "stuck_days is -1") {
		t.Errorf("stuck_days below none = %q", msg)
	}
}

// healthy has the stand-in answer the settings audit_settings reads as a seedbox sets them, with nothing to find.
func healthy(rt *rtorrenttest.Server) {
	for name, v := range map[string]any{"session.path": "/session/", "session.on_completion": 1, "directory.default": "/data", "pieces.hash.on_completion": 1, "method.get": map[string]any{}} {
		rt.Answer(name, v)
	}
}

// audit_settings finds what a real rTorrent cannot be made to show while it runs: no session folder, and this server reaching it across the network
// over its own port or plain http.
func TestAuditSettingsFindsHowRTorrentIsReached(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	healthy(rt)
	for address, want := range map[string]string{
		"scgi://192.0.2.7:5000":        "warning open_rpc_port network.scgi.open_port",
		"http://seedbox.example/RPC2":  "warning plain_http RTORRENT_SERVER",
		"https://seedbox.example/RPC2": "",
		"scgi://localhost:5000":        "",
		"scgi:///run/rtorrent.sock":    "",
	} {
		conn, err := rtorrentrpc.Dial(rt.URL(), rtorrentrpc.Options{})
		if err != nil {
			t.Fatal(err)
		}
		// where calls go is fixed when the connection is made; the address is only what a person is told
		conn.Address = address
		if got, _ := found(t, connected(t, conn), "audit_settings", nil); strings.Join(got, "; ") != want {
			t.Errorf("audit_settings reaching rTorrent at %s found %v, want %q", address, got, want)
		}
	}

	rt.Answer("session.path", "")
	rt.Answer("session.on_completion", 0)
	if got, _ := found(t, session(t, rt.URL(), Options{}), "audit_settings", nil); strings.Join(got, "; ") != "warning no_session session.path" {
		t.Errorf("audit_settings with no session found %v", got)
	}
	rt.Refuse("session.path", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := session(t, rt.URL(), Options{}).CallErr(t, "audit_settings", nil); !strings.Contains(msg, "unread") {
		t.Errorf("audit_settings unread = %q", msg)
	}
}

// audit_seeding finds complete downloads not seeding below a ratio of 1, and those seeding with nothing sent in the days given.
func TestAuditSeedingFindsDownloadsNotSeeding(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	oldSeconds := time.Now().Add(-40 * 24 * time.Hour).Unix()
	for _, d := range []rtorrenttest.Download{
		auditMade(1, "fine", nil),
		auditMade(2, "stopped", map[string]any{"d.state": 0, "d.is_active": 0, "d.ratio": 500}),
		auditMade(3, "paused private", map[string]any{"d.is_active": 0, "d.ratio": 0, "d.is_private": 1}),
		auditMade(4, "idle", map[string]any{"d.up.total": 0, "d.timestamp.finished": oldSeconds}),
		auditMade(5, "idle, finished unknown", map[string]any{"d.up.total": 0, "d.timestamp.finished": 0, "d.load_date": oldSeconds}),
		auditMade(6, "new", map[string]any{"d.up.total": 0, "d.timestamp.finished": time.Now().Unix()}),
		auditMade(7, "fetching", map[string]any{"d.complete": 0, "d.state": 0}),
	} {
		rt.Add(d)
	}

	got, out := found(t, s, "audit_seeding", nil)
	want := "warning stopped_below_ratio paused private; notice sent_nothing idle; notice sent_nothing idle, finished unknown; notice stopped_below_ratio stopped"
	if strings.Join(got, "; ") != want || out["checked"] != float64(6) {
		t.Errorf("audit_seeding found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	if got, _ := found(t, s, "audit_seeding", map[string]any{"idle_days": 0}); !strings.Contains(strings.Join(got, "; "), "sent_nothing new") {
		t.Errorf("audit_seeding with no days found %v", got)
	}
}

// audit_paths finds two downloads at one place of different sizes and one inside another's folder, however deep, and leaves a cross-seed of one size,
// and a folder beside another whose name begins the same.
func TestAuditPathsFindsDataThatMeets(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	single := func(n int, name, folder string, size int) rtorrenttest.Download {
		return auditMade(n, name, map[string]any{"d.is_multi_file": 0, "d.directory": folder, "d.size_bytes": size})
	}
	for _, d := range []rtorrenttest.Download{
		auditMade(1, "show", map[string]any{"d.directory": "/data/show"}),
		single(2, "extra.mkv", "/data/show/season 1", 10),
		single(3, "film.mkv", "/data", 10),
		single(4, "film.mkv", "/data/", 20),
		single(5, "same.iso", "/data", 30),
		single(6, "same.iso", "/data", 30),
		single(7, "beside.iso", "/data/show b", 30),
		auditMade(8, "show b", map[string]any{"d.directory": "/data/show b/x"}),
	} {
		rt.Add(d)
	}

	got, out := found(t, s, "audit_paths", nil)
	want := "critical shared_data film.mkv; critical shared_data film.mkv; warning inside_another extra.mkv"
	if strings.Join(got, "; ") != want || out["checked"] != float64(8) {
		t.Errorf("audit_paths found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
}

// A download rTorrent closed as space ran low is said by audit_space while rTorrent still says so, and not taken by audit_downloads for data that
// is wrong; once a tracker's word has cleared that, check_failed names both causes.
func TestADownloadStoppedForLowSpaceIsSaidSo(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	closed := map[string]any{"d.is_active": 0, "d.is_open": 0, "d.complete": 0, "d.left_bytes": 1 << 20, "d.free_diskspace": 0, "d.hashing_failed": 1}
	said := maps.Clone(closed)
	said["d.message"] = "Low diskspace."
	rt.Add(auditMade(1, "said", said))
	rt.Add(auditMade(2, "cleared", closed))

	if got, _ := found(t, s, "audit_space", nil); strings.Join(got, "; ") != "critical stopped_low_space said" {
		t.Errorf("audit_space found %v", got)
	}
	got, out := found(t, s, "audit_downloads", nil)
	if strings.Join(got, "; ") != "critical check_failed cleared; notice paused_part_way cleared" || !strings.Contains(acctest.Str(acctest.Rows(t, out["findings"], "findings")[0]["detail"]), "or it was stopped as space ran low") {
		t.Errorf("audit_downloads found %v (%v)", got, out)
	}
}
