//go:build acceptance

package tools_test

import (
	"encoding/base64"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// A torrent is added from each place it can come from: itself, a file on this machine, a file on rTorrent's, a web address, and a magnet link. Each
// is set up as asked, and one rTorrent holds already is refused.
func TestDownloadAddAddsATorrentFromEachPlace(t *testing.T) {
	_ = suite.Call(t, "view_add", map[string]any{"name": "made"})
	hash, tor := added(t, testenv.TorrentOf{Name: "add-data", Size: 64 << 10}, map[string]any{"label": "made", "priority": "high"})
	settles(t, hash, "seeding")
	got := suite.Call(t, "download_get", map[string]any{"hash": hash})
	if got["name"] != "add-data" || got["label"] != "made" || got["priority"] != "high" || got["directory"] != madeFolder || got["path"] != tor.Data {
		t.Errorf("the download added from the torrent itself = %v", got)
	}
	if msg := suite.CallErr(t, "download_add", map[string]any{"data": base64.StdEncoding.EncodeToString(tor.Raw)}); !strings.Contains(msg, "rTorrent holds this torrent already, as add-data ("+hash+")") {
		t.Errorf("adding a torrent rTorrent holds = %q", msg)
	}

	local := filepath.Join(t.TempDir(), "add-local.torrent")
	for _, c := range []struct {
		name string
		from func(*testenv.Torrent) map[string]any
	}{
		{"add-local", func(tor *testenv.Torrent) map[string]any {
			if err := os.WriteFile(local, tor.Raw, 0o600); err != nil {
				t.Fatal(err)
			}

			return map[string]any{"local_file": local}
		}},
		{"add-path", func(tor *testenv.Torrent) map[string]any { return map[string]any{"path": tor.File} }},
		{"add-url", func(tor *testenv.Torrent) map[string]any { return map[string]any{"url": tor.URL} }},
	} {
		other, err := env.MakeTorrent(t.Context(), testenv.TorrentOf{Name: c.name, Size: 32 << 10})
		if err != nil {
			t.Fatal(err)
		}
		args := c.from(other)
		args["directory"], args["start"] = madeFolder, false
		answer := suite.Call(t, "download_add", args)
		hash := acctest.Str(answer["hash"])
		removed(t, hash, other.Data, other.File)
		if answer["name"] != c.name || len(hash) != 40 || state(t, hash) != "stopped" {
			t.Errorf("download_add %v = %v, want %s added and left stopped", args, answer, c.name)
		}
	}

	// a magnet link's download is known by its hash until a peer gives it the torrent, which none here will; a dry run says the hash a torrent has
	tor, err := env.MakeTorrent(t.Context(), testenv.TorrentOf{Name: "add-magnet", Size: 32 << 10, Missing: true})
	if err != nil {
		t.Fatal(err)
	}
	dry := suite.Call(t, "download_add", map[string]any{"data": base64.StdEncoding.EncodeToString(tor.Raw), "dry_run": true})
	magnet := acctest.Str(dry["hash"])
	if !acctest.IsBool(dry["dry_run"], true) || len(magnet) != 40 {
		t.Fatalf("a dry run = %v, want the hash it would add", dry)
	}
	got = suite.Call(t, "download_add", map[string]any{"url": "magnet:?xt=urn:btih:" + strings.ToLower(magnet), "views": []string{"made"}})
	removed(t, magnet, tor.File)
	if got["hash"] != magnet || !strings.Contains(changes(t, got), "put it in the view made") {
		t.Errorf("download_add of a magnet link = %v", got)
	}
	if got := suite.Call(t, "download_get", map[string]any{"hash": magnet}); !slices.Contains(acctest.Strs(t, got["views"], "views"), "made") {
		t.Errorf("the magnet link's download = %v", got)
	}
}

// A download is stopped, started, paused, gone on with and checked, and each tool leaves alone one that is as it asks already.
func TestADownloadIsStoppedStartedPausedAndChecked(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "steps", Size: 64 << 10}, nil)
	settles(t, hash, "seeding")
	hashes := map[string]any{"hashes": []string{hash}}

	for _, c := range []struct{ tool, did, then string }{
		{"download_pause", "paused", "paused"},
		{"download_resume", "went on with", "seeding"},
		{"download_stop", "stopped", "stopped"},
		{"download_resume", "started", "seeding"},
		{"download_stop", "stopped", "stopped"},
		{"download_start", "started", "seeding"},
		{"download_check", "began checking", "seeding"},
	} {
		if got := suite.Call(t, c.tool, hashes); !strings.HasPrefix(changes(t, got), c.did+" steps") {
			t.Errorf("%s = %v, want it %s", c.tool, got, c.did)
		}
		settles(t, hash, c.then)
	}

	if got := suite.Call(t, "download_start", hashes); changes(t, got) != "" || !strings.Contains(acctest.Str(got["note"]), "is seeding already") {
		t.Errorf("starting a download that is going = %v", got)
	}
	var open int64
	_ = suite.Call(t, "download_stop", hashes)
	if err := rpc.Call(t.Context(), "d.is_open", []any{hash}, &open); err != nil || open != 0 {
		t.Errorf("a stopped download is open: %d, %v", open, err)
	}
}

// download_edit changes a download's label, priority, views, throttle and custom fields, stopping it for the moment its throttle changes, as
// rTorrent needs, and starting it again.
func TestDownloadEditChangesWhatIsKeptOnADownload(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "edit", Size: 64 << 10}, nil)
	settles(t, hash, "seeding")
	_ = suite.Call(t, "view_add", map[string]any{"name": "made"})

	got := suite.Call(t, "download_edit", map[string]any{"hashes": []string{hash}, "label": "edited", "priority": "low", "throttle": "fixtures", "add_views": []string{"made"}, "custom": map[string]string{"source": "test"}})
	if len(acctest.Strs(t, got["changes"], "changes")) != 5 {
		t.Errorf("download_edit = %v, want five changes", got)
	}
	settles(t, hash, "seeding")
	got = suite.Call(t, "download_get", map[string]any{"hash": hash})
	if got["label"] != "edited" || got["priority"] != "low" || got["throttle"] != "fixtures" || acctest.Object(t, got["custom"], "custom")["source"] != "test" || !slices.Contains(acctest.Strs(t, got["views"], "views"), "made") {
		t.Errorf("the download edited = %v", got)
	}
	if listed := suite.Call(t, "download_list", map[string]any{"view": "made"}); acctest.NumOr0(listed["total"]) != 1 {
		t.Errorf("the view made = %v, want the download put in it", listed)
	}

	got = suite.Call(t, "download_edit", map[string]any{"hashes": []string{hash}, "label": "", "throttle": "", "remove_views": []string{"made"}, "custom": map[string]string{"source": ""}})
	if len(acctest.Strs(t, got["changes"], "changes")) != 4 {
		t.Errorf("undoing the edit = %v, want four changes", got)
	}
	got = suite.Call(t, "download_get", map[string]any{"hash": hash})
	if got["label"] != "" || got["throttle"] != nil || slices.Contains(acctest.Strs(t, got["views"], "views"), "made") {
		t.Errorf("the download with the edit undone = %v", got)
	}
	if msg := suite.CallErr(t, "download_edit", map[string]any{"hashes": []string{hash}, "throttle": "nosuchthrottle"}); !strings.Contains(msg, `no throttle named "nosuchthrottle"`) {
		t.Errorf("a throttle rTorrent lacks = %q", msg)
	}
}

// A download's files are chosen to be fetched or not, and file_list shows each as it is.
func TestFileEditChoosesWhichFilesAreFetched(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "files", Size: 16 << 10, Files: 3, Missing: true}, map[string]any{"start": false})

	got := suite.Call(t, "file_edit", map[string]any{"hash": hash, "files": []int{0}, "path": "2.bin", "priority": "off"})
	if changes(t, got) != "set 0.bin to off; set 2.bin to off" {
		t.Errorf("file_edit = %v", got)
	}
	files := acctest.Rows(t, suite.Call(t, "file_list", map[string]any{"hash": hash})["files"], "files")
	priorities := make([]string, 0, len(files))
	for _, f := range files {
		priorities = append(priorities, acctest.Str(f["priority"]))
	}
	if strings.Join(priorities, " ") != "off normal off" {
		t.Errorf("the files' priorities = %v", priorities)
	}
	_ = suite.Call(t, "file_edit", map[string]any{"hash": hash, "files": []int{0, 1}, "priority": "high"})
	if f := acctest.Rows(t, suite.Call(t, "file_list", map[string]any{"hash": hash})["files"], "files"); f[0]["priority"] != "high" || f[1]["priority"] != "high" {
		t.Errorf("the files made high = %v", f)
	}
}

// A download's data is moved on rTorrent's machine and rTorrent goes on with it there: one file, a folder, and data moved by hand that rTorrent is
// only told of. A caller rTorrent does not trust is refused before anything is stopped.
func TestDownloadMoveMovesTheDataAndGoesOnWithIt(t *testing.T) {
	one, tor := added(t, testenv.TorrentOf{Name: "move-one", Size: 64 << 10}, nil)
	folder, folderTor := added(t, testenv.TorrentOf{Name: "move-folder", Size: 16 << 10, Files: 2}, nil)
	settles(t, one, "seeding")
	settles(t, folder, "seeding")
	_ = suite.Call(t, "download_pause", map[string]any{"hashes": []string{folder}})
	moved := path.Join(madeFolder, "moved")
	removed(t, one, moved)

	got := suite.Call(t, "download_move", map[string]any{"hashes": []string{one, folder}, "directory": moved})
	if len(acctest.Strs(t, got["changes"], "changes")) != 2 {
		t.Errorf("download_move = %v", got)
	}
	settles(t, one, "seeding")
	settles(t, folder, "paused")
	if file := suite.Call(t, "download_get", map[string]any{"hash": one}); file["path"] != path.Join(moved, "move-one") || !exists(t, path.Join(moved, "move-one")) || exists(t, tor.Data) {
		t.Errorf("the file moved = %v", file)
	}
	if dir := suite.Call(t, "download_get", map[string]any{"hash": folder}); dir["path"] != path.Join(moved, "move-folder") || !exists(t, path.Join(moved, "move-folder", "1.bin")) || exists(t, folderTor.Data) {
		t.Errorf("the folder moved = %v", dir)
	}
	if again := suite.Call(t, "download_move", map[string]any{"hashes": []string{one}, "directory": moved + "/"}); !strings.Contains(acctest.Str(again["note"]), "is in "+moved+" already") {
		t.Errorf("moving a download to where it is = %v", again)
	}

	// what is in the way is not moved over, and the download is left as it was
	if _, err := env.Exec(t.Context(), "sh", "-c", "mkdir -p "+tor.Data+" && touch "+tor.Data+"/move-one"); err != nil {
		t.Fatal(err)
	}
	if msg := suite.CallErr(t, "download_move", map[string]any{"hashes": []string{one}, "directory": tor.Data}); !strings.Contains(msg, "has move-one in it already") {
		t.Errorf("a move onto a file of the same name = %q", msg)
	}
	settles(t, one, "seeding")

	// data moved by hand, and rTorrent told
	_ = suite.Call(t, "download_stop", map[string]any{"hashes": []string{one}})
	if _, err := env.Exec(t.Context(), "sh", "-c", "rm -rf "+tor.Data+" && mv "+path.Join(moved, "move-one")+" "+madeFolder); err != nil {
		t.Fatal(err)
	}
	got = suite.Call(t, "download_move", map[string]any{"hashes": []string{one}, "directory": madeFolder, "move_data": false})
	if !strings.HasPrefix(changes(t, got), "told rTorrent move-one") {
		t.Errorf("telling rTorrent of data moved by hand = %v", got)
	}
	_ = suite.Call(t, "download_start", map[string]any{"hashes": []string{one}})
	settles(t, one, "seeding")

	if !distrusts(t) {
		return
	}
	untrusted := untrustedSession(t)
	if msg := untrusted.CallErr(t, "download_move", map[string]any{"hashes": []string{one}, "directory": moved}); !strings.Contains(msg, "rTorrent runs no program for a caller it does not trust") {
		t.Errorf("a move by a caller rTorrent does not trust = %q", msg)
	}
	settles(t, one, "seeding")
}

// Without confirm nothing is removed; with it the download goes, and with delete_data its data too. A caller rTorrent does not trust cannot delete
// data.
func TestDownloadRemoveRemovesADownloadAndItsData(t *testing.T) {
	keep, keepTor := added(t, testenv.TorrentOf{Name: "remove-keep", Size: 16 << 10}, map[string]any{"start": false})
	gone, goneTor := added(t, testenv.TorrentOf{Name: "remove-data", Size: 16 << 10, Files: 2}, nil)
	settles(t, gone, "seeding")

	got := suite.Call(t, "download_remove", map[string]any{"hashes": []string{keep, gone}, "delete_data": true})
	if acctest.IsBool(got["removed"], true) || len(acctest.Strs(t, got["would_go"], "would_go")) != 4 || state(t, keep) != "stopped" {
		t.Errorf("a removal without confirm = %v", got)
	}

	if distrusts(t) {
		untrusted := untrustedSession(t)
		if msg := untrusted.CallErr(t, "download_remove", map[string]any{"hashes": []string{gone}, "delete_data": true, "confirm": true}); !strings.Contains(msg, "does not trust") || !exists(t, goneTor.Data) {
			t.Errorf("deleting data for a caller rTorrent does not trust = %q", msg)
		}
	}

	if got := suite.Call(t, "download_remove", map[string]any{"hashes": []string{keep}, "confirm": true}); !acctest.IsBool(got["removed"], true) || !exists(t, keepTor.Data) {
		t.Errorf("a removal keeping the data = %v", got)
	}
	if got := suite.Call(t, "download_remove", map[string]any{"hashes": []string{gone}, "delete_data": true, "confirm": true}); !acctest.IsBool(got["removed"], true) || exists(t, goneTor.Data) {
		t.Errorf("a removal deleting the data = %v", got)
	}
	for _, hash := range []string{keep, gone} {
		if msg := suite.CallErr(t, "download_get", map[string]any{"hash": hash}); !strings.Contains(msg, "rTorrent holds no download") {
			t.Errorf("a removed download = %q", msg)
		}
	}
}

// untrustedSession is a session of every tool over rTorrent's SCGI port, as a caller rTorrent does not trust.
func untrustedSession(t *testing.T) *acctest.Suite {
	t.Helper()

	conn, err := env.ConnectSCGI(rtorrentrpc.Options{Untrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := served(t.Context(), conn, everything())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Session.Close() })

	return s
}
