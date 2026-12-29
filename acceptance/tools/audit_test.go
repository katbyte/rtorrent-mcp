//go:build acceptance

package tools_test

import (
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
	if acctest.NumOr0(all["critical"]) < 1 || acctest.NumOr0(all["warning"]) < 2 || len(acctest.Rows(t, all["audits"], "audits")) != 6 || !strings.HasPrefix(finding(t, all, hash), "critical will_not_fit") {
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
