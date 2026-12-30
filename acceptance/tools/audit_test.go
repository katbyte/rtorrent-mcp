//go:build acceptance

package tools_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
)

// finding is the check an audit found of a download or a folder, or "" for none.
func finding(t *testing.T, got map[string]any, of string) string {
	t.Helper()

	var checks []string
	for _, f := range acctest.Rows(t, got["findings"], "findings") {
		if f["hash"] == of || f["name"] == of {
			checks = append(checks, acctest.Str(f["severity"])+" "+acctest.Str(f["check"]))
		}
	}

	return strings.Join(checks, ", ")
}

// audit_downloads finds the made-up download with nothing to fetch from, and downloads whose data rTorrent found wrong: unreadable, and gone.
func TestAuditDownloadsFindsWhatCannotGetOn(t *testing.T) {
	unreadable, tor := added(t, testenv.TorrentOf{Name: "audit-unreadable", Size: 64 << 10}, nil)
	gone, goneTor := added(t, testenv.TorrentOf{Name: "audit-gone", Size: 64 << 10}, nil)
	settles(t, unreadable, "seeding")
	settles(t, gone, "seeding")

	// data rTorrent may no longer read fails its check, and data deleted is found missing when the download is next started
	if _, err := env.Exec(t.Context(), "chmod", "000", tor.Data); err != nil {
		t.Fatal(err)
	}
	_ = suite.Call(t, "download_check", map[string]any{"hashes": []string{unreadable}})
	if _, err := env.Exec(t.Context(), "rm", goneTor.Data); err != nil {
		t.Fatal(err)
	}
	_ = suite.Call(t, "download_stop", map[string]any{"hashes": []string{gone}})
	_ = suite.Call(t, "download_start", map[string]any{"hashes": []string{gone}})

	var got map[string]any
	eventually(t, "the audit to find both", func() bool {
		got = suite.Call(t, "audit_downloads", map[string]any{"limit": 100})

		return finding(t, got, unreadable) != "" && strings.Contains(finding(t, got, gone), "data_error")
	})
	if f := finding(t, got, unreadable); f != "critical check_failed" {
		t.Errorf("the download whose data cannot be read is found as %q", f)
	}
	if f := finding(t, got, gone); f != "critical data_error, notice stopped_part_way" {
		t.Errorf("the download whose data is gone is found as %q", f)
	}
	if f := finding(t, got, downloads.Stuck.Hash); f != "warning nothing_to_fetch_from" {
		t.Errorf("the download with nothing to fetch from is found as %q", f)
	}
	for _, d := range []testenv.Download{downloads.Seeding, downloads.Private, downloads.Leeching, downloads.Stopped} {
		if f := finding(t, got, d.Hash); f != "" && (d != downloads.Stopped || f != "notice stopped_part_way") {
			t.Errorf("%s is found as %q", d.Name, f)
		}
	}
	if acctest.NumOr0(got["checked"]) < 7 {
		t.Errorf("audit_downloads checked %v", got["checked"])
	}
}

// audit_trackers finds a download whose tracker no longer knows it, one whose only tracker is down, and a private one with no tracker to ask.
func TestAuditTrackersFindsDownloadsTheirTrackersDoNotServe(t *testing.T) {
	removedThere, _ := added(t, testenv.TorrentOf{Name: "audit-unregistered", Size: 16 << 10, Tracker: testenv.Unregistered}, nil)
	private, _ := added(t, testenv.TorrentOf{Name: "audit-private", Size: 16 << 10, Private: true}, nil)
	settles(t, private, "seeding")
	_ = suite.Call(t, "tracker_edit", map[string]any{"hash": private, "index": 0, "enabled": false})

	var got map[string]any
	eventually(t, "the tracker to say it does not know the torrent", func() bool {
		got = suite.Call(t, "audit_trackers", map[string]any{"limit": 100})

		return finding(t, got, removedThere) != ""
	})
	for hash, want := range map[string]string{removedThere: "critical unregistered", private: "warning no_tracker", downloads.Stuck.Hash: "warning trackers_failing", downloads.Seeding.Hash: "", downloads.Stopped.Hash: ""} {
		if f := finding(t, got, hash); f != want {
			t.Errorf("%s is found as %q, want %q", hash, f, want)
		}
	}
}

// audit_space finds a download larger than the disk it is kept on, and a disk with less free than asked for.
func TestAuditSpaceFindsWhatWillNotFit(t *testing.T) {
	var free float64
	if err := rpc.Call(t.Context(), "d.free_diskspace", []any{downloads.Seeding.Hash}, &free); err != nil || free <= 0 {
		t.Fatalf("the free space where the made-up downloads are = %v, %v", free, err)
	}
	huge := testenv.Huge("audit-huge", int64(free)*2)
	got := suite.Call(t, "download_add", map[string]any{"data": base64.StdEncoding.EncodeToString(huge), "directory": madeFolder})
	hash := acctest.Str(got["hash"])
	removed(t, hash, madeFolder+"/audit-huge")
	eventually(t, "the huge download to start", func() bool { return state(t, hash) == "downloading" })

	got = suite.Call(t, "audit_space", map[string]any{"limit": 100})
	if f := finding(t, got, hash); f != "critical will_not_fit" {
		t.Errorf("the download larger than the disk is found as %q (%v)", f, got)
	}
	got = suite.Call(t, "audit_space", map[string]any{"min_free_bytes": int64(free) * 4, "limit": 100})
	if acctest.Object(t, got["by_check"], "by_check")["low_space"] == nil {
		t.Errorf("a disk with less free than asked for is not found: %v", got)
	}

	all := suite.Call(t, "audit_all", map[string]any{"limit": 200})
	if acctest.NumOr0(all["critical"]) < 1 || acctest.NumOr0(all["warning"]) < 2 || len(acctest.Rows(t, all["audits"], "audits")) != 8 || all["failed"] != nil || !strings.HasPrefix(finding(t, all, hash), "critical will_not_fit") {
		t.Errorf("audit_all = %v", all)
	}
}

// audit_seeding finds a complete download stopped below a ratio of 1, more gravely for a private one, and one seeding that has sent nothing.
func TestAuditSeedingFindsDownloadsNotSeeding(t *testing.T) {
	public, _ := added(t, testenv.TorrentOf{Name: "audit-stopped", Size: 16 << 10}, nil)
	private, _ := added(t, testenv.TorrentOf{Name: "audit-stopped-private", Size: 16 << 10, Private: true}, nil)
	for _, hash := range []string{public, private} {
		settles(t, hash, "seeding")
		_ = suite.Call(t, "download_stop", map[string]any{"hashes": []string{hash}})
	}

	got := suite.Call(t, "audit_seeding", map[string]any{"limit": 100})
	for hash, want := range map[string]string{public: "notice stopped_below_ratio", private: "warning stopped_below_ratio", downloads.Seeding.Hash: "", downloads.Stuck.Hash: ""} {
		if f := finding(t, got, hash); f != want {
			t.Errorf("%s is found as %q, want %q", hash, f, want)
		}
	}

	// nobody fetches the made-up download that is seeding, so it has sent nothing since it was loaded
	if f := finding(t, suite.Call(t, "audit_seeding", map[string]any{"idle_days": 0, "limit": 100}), downloads.Seeding.Hash); f != "notice sent_nothing" {
		t.Errorf("the download seeding with nothing sent is found as %q", f)
	}
	if msg := suite.CallErr(t, "audit_seeding", map[string]any{"idle_days": -1}); !strings.Contains(msg, "idle_days is -1") {
		t.Errorf("idle_days below none = %q", msg)
	}
}

// audit_paths finds two downloads kept at one place with different sizes, and one kept inside another's folder.
func TestAuditPathsFindsDataThatMeets(t *testing.T) {
	small, _ := added(t, testenv.TorrentOf{Name: "audit-shared", Size: 16 << 10}, map[string]any{"start": false})
	large, _ := added(t, testenv.TorrentOf{Name: "audit-shared", Size: 32 << 10}, map[string]any{"start": false})
	outer, _ := added(t, testenv.TorrentOf{Name: "audit-outer", Size: 4 << 10, Files: 2}, map[string]any{"start": false})
	inner, _ := added(t, testenv.TorrentOf{Name: "audit-inner", Size: 4 << 10}, map[string]any{"start": false, "directory": madeFolder + "/audit-outer"})

	got := suite.Call(t, "audit_paths", map[string]any{"limit": 100})
	for hash, want := range map[string]string{small: "critical shared_data", large: "critical shared_data", inner: "warning inside_another", outer: "", downloads.Seeding.Hash: ""} {
		if f := finding(t, got, hash); f != want {
			t.Errorf("%s is found as %q, want %q (%v)", hash, f, want, got)
		}
	}
}

// audit_settings finds nothing wrong with the test rTorrent as its config sets it, and finds each setting a test changes for the while.
func TestAuditSettingsFindsSettingsThatPutDownloadsAtRisk(t *testing.T) {
	if got := suite.Call(t, "audit_settings", nil); len(acctest.Rows(t, got["findings"], "findings")) != 0 || acctest.NumOr0(got["checked"]) != 5 {
		t.Errorf("audit_settings of the test rTorrent = %v", got)
	}

	for name, to := range map[string]any{"directory.default": "", "pieces.hash.on_completion": 0, "session.on_completion": 0} {
		was := settingNow(t, name)
		t.Cleanup(func() { _ = suite.Call(t, "setting_set", map[string]any{"name": name, "value": was}) })
		_ = suite.Call(t, "setting_set", map[string]any{"name": name, "value": to})
	}
	got := suite.Call(t, "audit_settings", nil)
	for name, want := range map[string]string{"directory.default": "notice no_download_folder", "pieces.hash.on_completion": "notice not_checked_when_done", "session.on_completion": "notice not_saved_when_done"} {
		if f := finding(t, got, name); f != want {
			t.Errorf("%s is found as %q, want %q", name, f, want)
		}
	}
}

// A magnet link whose torrent has not come is listed by the name its link gives, and audit_downloads finds it once it has waited stuck_days: no
// peer here gives it its torrent.
func TestAMagnetIsNamedByItsLinkAndFoundStuck(t *testing.T) {
	const hash = "ABCDEF0123456789ABCDEF0123456789ABCDEF01"
	_ = suite.Call(t, "download_add", map[string]any{"url": "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=Audit.Magnet.2020.1080p&tr=" + testenv.TrackerDown})
	// an older rTorrent keeps the link's own file in the download folder, and leaves it there
	removed(t, hash, "/data/"+hash+".meta")

	var rows []map[string]any
	eventually(t, "the magnet link to be listed by its name", func() bool {
		rows = acctest.Rows(t, suite.Call(t, "download_list", map[string]any{"name": "audit.magnet"})["downloads"], "downloads")

		return len(rows) == 1
	})
	if rows[0]["hash"] != hash || rows[0]["name"] != "Audit.Magnet.2020.1080p" || !acctest.IsBool(rows[0]["magnet"], true) || rows[0]["label"] != "" {
		t.Errorf("the magnet link is listed as %v", rows[0])
	}
	if got := suite.Call(t, "download_get", map[string]any{"hash": hash}); got["name"] != "Audit.Magnet.2020.1080p" {
		t.Errorf("download_get of the magnet link = %v", got)
	}

	var got map[string]any
	eventually(t, "the magnet link to be found waiting", func() bool {
		got = suite.Call(t, "audit_downloads", map[string]any{"stuck_days": 0, "limit": 200})

		return finding(t, got, hash) != ""
	})
	if f := finding(t, got, hash); f != "warning magnet_stuck" {
		t.Errorf("the magnet link with no days to wait is found as %q", f)
	}
	for _, f := range acctest.Rows(t, got["findings"], "findings") {
		if f["hash"] == hash && (f["name"] != "Audit.Magnet.2020.1080p" || !strings.Contains(acctest.Str(f["detail"]), `search for "Audit.Magnet.2020.1080p" where you find torrents`)) {
			t.Errorf("the magnet link is said as %v", f)
		}
	}
	if f := finding(t, suite.Call(t, "audit_downloads", map[string]any{"limit": 200}), hash); f != "warning nothing_to_fetch_from" {
		t.Errorf("the magnet link added just now is found as %q", f)
	}
	if f := finding(t, suite.Call(t, "audit_orphans", map[string]any{"limit": 200}), "/data/"+hash+".meta"); f != "" {
		t.Errorf("the magnet link's own file is found as %q", f)
	}
	if f := finding(t, suite.Call(t, "audit_downloads", map[string]any{"stuck_days": 0, "limit": 200}), downloads.Stuck.Hash); f != "warning stuck_part_way" {
		t.Errorf("the download with nothing to fetch from, with no days to wait, is found as %q", f)
	}
	if msg := suite.CallErr(t, "audit_downloads", map[string]any{"stuck_days": -1}); !strings.Contains(msg, "stuck_days is -1") {
		t.Errorf("stuck_days below none = %q", msg)
	}
}

// audit_orphans finds a folder in rTorrent's download folder that no download owns, with its size, and a download whose data was removed from
// under it; a caller rTorrent does not trust is told why it cannot look.
func TestAuditOrphansFindsDataNoDownloadOwns(t *testing.T) {
	const left = "/data/audit-left-behind"
	if _, err := env.Exec(t.Context(), "sh", "-c", "mkdir -p "+left+" && head -c 262144 /dev/urandom > "+left+"/film.bin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = env.Exec(context.Background(), "rm", "-rf", left) })

	got := suite.Call(t, "audit_orphans", map[string]any{"limit": 200})
	if f := finding(t, got, left); f != "notice no_download" || acctest.NumOr0(got["size_bytes"]) < 262144 {
		t.Errorf("the folder no download owns is found as %q (%v)", f, got)
	}
	for _, f := range acctest.Rows(t, got["findings"], "findings") {
		if f["name"] == left && (acctest.NumOr0(f["size_bytes"]) < 262144 || !strings.Contains(acctest.Str(f["detail"]), "on disk")) {
			t.Errorf("the folder no download owns is said as %v", f)
		}
	}
	// the folder the made-up downloads keep their data under is above them, so it is owned
	if f := finding(t, got, "/data/seed"); f != "" {
		t.Errorf("the folder the made-up downloads are kept in is found as %q", f)
	}

	gone, tor := added(t, testenv.TorrentOf{Name: "audit-orphan-gone", Size: 64 << 10}, nil)
	kept, _ := added(t, testenv.TorrentOf{Name: "audit-orphan-kept", Size: 64 << 10}, nil)
	settles(t, gone, "seeding")
	settles(t, kept, "seeding")
	if _, err := env.Exec(t.Context(), "rm", tor.Data); err != nil {
		t.Fatal(err)
	}
	got = suite.Call(t, "audit_orphans", map[string]any{"folders": []string{madeFolder}, "limit": 200})
	if f := finding(t, got, gone); f != "critical data_missing" {
		t.Errorf("the download whose data was removed is found as %q (%v)", f, got)
	}
	if f := finding(t, got, kept) + finding(t, got, madeFolder+"/audit-orphan-kept"); f != "" {
		t.Errorf("the download whose data is there is found as %q", f)
	}

	if !distrusts(t) {
		return
	}
	if msg := untrustedSession(t).CallErr(t, "audit_orphans", nil); !strings.Contains(msg, "rTorrent runs no program for a caller it does not trust") {
		t.Errorf("audit_orphans by a caller rTorrent does not trust = %q", msg)
	}
}

// audit_duplicates finds two releases of one film, by their names, and says which to keep.
func TestAuditDuplicatesFindsOneThingFetchedMoreThanOnce(t *testing.T) {
	small, _ := added(t, testenv.TorrentOf{Name: "Audit.Twice.2019.720p", Size: 16 << 10}, map[string]any{"start": false})
	large, _ := added(t, testenv.TorrentOf{Name: "Audit.Twice.2019.1080p", Size: 32 << 10}, map[string]any{"start": false})

	got := suite.Call(t, "audit_duplicates", map[string]any{"limit": 200})
	for hash, want := range map[string]string{small: "notice same_title", large: "notice same_title", downloads.Seeding.Hash: "", downloads.Private.Hash: ""} {
		if f := finding(t, got, hash); f != want {
			t.Errorf("%s is found as %q, want %q (%v)", hash, f, want, got)
		}
	}
	for _, f := range acctest.Rows(t, got["findings"], "findings") {
		if f["hash"] == small && !strings.Contains(acctest.Str(f["detail"]), `one of 2 downloads of "audit twice 2019"`) {
			t.Errorf("the smaller release is said as %v", f)
		}
	}
}

// More entries than rTorrent gives one program are all measured, and a folder finished downloads are moved to is looked in only when it is
// named, with what is there said apart. orphan_remove deletes what the audit names and nothing a download keeps, and what is where finished
// downloads go only when told.
func TestOrphanRemoveDeletesWhatNoDownloadOwns(t *testing.T) {
	const many, done = "/data/audit-many", "/data/audit-done"
	if _, err := env.Exec(t.Context(), "sh", "-c", "mkdir -p "+many+" "+done+"/waiting && for i in $(seq 1 150); do echo x > "+many+"/$i.bin; done && echo x > "+done+"/waiting/film.bin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = env.Exec(context.Background(), "rm", "-rf", many, done) })

	got := suite.Call(t, "audit_orphans", map[string]any{"folders": []string{many}, "limit": 500})
	rows := acctest.Rows(t, got["findings"], "findings")
	if len(rows) != 150 || acctest.NumOr0(got["size_bytes"]) < 150 {
		t.Errorf("150 files no download owns are found as %d, holding %v", len(rows), got["size_bytes"])
	}
	for _, f := range rows {
		if !strings.Contains(acctest.Str(f["detail"]), "it holds ") {
			t.Fatalf("a file among 150 was not measured: %v", f)
		}
	}

	// where finished downloads go is not looked in unless named
	if f := finding(t, suite.Call(t, "audit_orphans", map[string]any{"limit": 500}), done+"/waiting"); f != "" {
		t.Errorf("what is where finished downloads go is found as %q without the folder named", f)
	}
	got = suite.Call(t, "audit_orphans", map[string]any{"finished_folders": []string{done}, "limit": 500})
	if f := finding(t, got, done+"/waiting"); f != "notice no_download_finished" || acctest.NumOr0(got["finished_bytes"]) == 0 {
		t.Errorf("what is where finished downloads go is found as %q (%v)", f, got)
	}

	kept, tor := added(t, testenv.TorrentOf{Name: "orphan-remove-kept", Size: 16 << 10}, nil)
	settles(t, kept, "seeding")
	for want, args := range map[string]map[string]any{
		"is not deleted: audit_orphans":                 {"paths": []string{tor.Data}, "folders": []string{madeFolder}, "confirm": true},
		"where finished downloads are moved to":         {"paths": []string{done + "/waiting"}, "finished_folders": []string{done}, "confirm": true},
		done + "/waiting is not deleted: audit_orphans": {"paths": []string{done + "/waiting"}, "finished": true, "confirm": true},
	} {
		if msg := suite.CallErr(t, "orphan_remove", args); !strings.Contains(msg, want) {
			t.Errorf("orphan_remove %v = %q, want it to say %q", args, msg, want)
		}
	}
	if !exists(t, tor.Data) || !exists(t, done+"/waiting/film.bin") {
		t.Fatal("a removal that was refused deleted something")
	}

	got = suite.Call(t, "orphan_remove", map[string]any{"paths": []string{many + "/1.bin", many + "/2.bin"}, "folders": []string{many}})
	if acctest.IsBool(got["removed"], true) || len(acctest.Strs(t, got["would_go"], "would_go")) != 2 || !exists(t, many+"/1.bin") {
		t.Errorf("orphan_remove without confirm = %v", got)
	}
	got = suite.Call(t, "orphan_remove", map[string]any{"paths": []string{many + "/1.bin", many + "/2.bin"}, "folders": []string{many}, "confirm": true})
	if !acctest.IsBool(got["removed"], true) || exists(t, many+"/1.bin") || exists(t, many+"/2.bin") || !exists(t, many+"/3.bin") {
		t.Errorf("orphan_remove with confirm = %v", got)
	}
	got = suite.Call(t, "orphan_remove", map[string]any{"paths": []string{done + "/waiting"}, "finished_folders": []string{done}, "finished": true, "confirm": true})
	if !acctest.IsBool(got["removed"], true) || exists(t, done+"/waiting") || !exists(t, done) {
		t.Errorf("orphan_remove of what is where finished downloads go = %v", got)
	}

	if distrusts(t) {
		if msg := untrustedSession(t).CallErr(t, "orphan_remove", map[string]any{"paths": []string{many + "/3.bin"}, "folders": []string{many}, "confirm": true}); !strings.Contains(msg, "does not trust") || !exists(t, many+"/3.bin") {
			t.Errorf("orphan_remove by a caller rTorrent does not trust = %q", msg)
		}
	}
}
