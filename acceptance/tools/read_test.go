//go:build acceptance

package tools_test

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// server_info names the rTorrent it reaches, and says so over its own SCGI port as through the web server in front of it.
func TestServerInfoSaysWhatRTorrentThisIs(t *testing.T) {
	got := suite.Call(t, "server_info", nil)
	if !strings.HasPrefix(acctest.Str(got["version"]), "0.16.") || got["libtorrent_version"] != got["version"] || acctest.Str(got["hostname"]) == "" {
		t.Errorf("server_info = %v, want rTorrent 0.16, the same libtorrent, and the machine it runs on", got)
	}
	if acctest.NumOr0(got["downloads"]) < 5 || got["download_folder"] != "/data/" && got["download_folder"] != "/data" {
		t.Errorf("server_info = %v, want the five made-up downloads and the folder the test rTorrent puts downloads in", got)
	}

	// a caller rTorrent does not trust is told what it will not say, and not refused
	conn, err := env.ConnectSCGI(rtorrentrpc.Options{Untrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	untrusted, err := served(t.Context(), conn, toolsOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = untrusted.Session.Close() })
	got = untrusted.Call(t, "server_info", nil)
	if !strings.HasPrefix(acctest.Str(got["version"]), "0.16.") || strings.Contains(acctest.Str(got["note"]), "does not trust") != distrusts(t) {
		t.Errorf("server_info over SCGI as an untrusted caller = %v, want the version and a note of what it would not say", got)
	}
}

// download_list lists each made-up download in its state, narrowed by view, label and name.
func TestDownloadListShowsEachDownloadAsItIs(t *testing.T) {
	got := suite.Call(t, "download_list", map[string]any{"view": testenv.View})
	byName := map[string]map[string]any{}
	for _, row := range acctest.Rows(t, got["downloads"], "downloads") {
		byName[acctest.Str(row["name"])] = row
	}
	if len(byName) != 5 || acctest.NumOr0(got["total"]) != 5 {
		t.Fatalf("download_list of the made-up downloads' view = %v, want the five of them", got)
	}

	for name, want := range map[string]string{downloads.Seeding.Name: "seeding", downloads.Private.Name: "seeding", downloads.Stopped.Name: "stopped", downloads.Leeching.Name: "downloading"} {
		if row := byName[name]; row["state"] != want || row["hash"] != downloads.Seeding.Hash && name == downloads.Seeding.Name {
			t.Errorf("%s is listed as %v, want it %s", name, row, want)
		}
	}
	if row := byName[downloads.Seeding.Name]; row["label"] != testenv.Label || row["percent_done"] != float64(100) || row["size_bytes"] != float64(1<<20) {
		t.Errorf("the seeding download is listed as %v, want its label, all of it here, and its size", row)
	}
	if row := byName[downloads.Private.Name]; !acctest.IsBool(row["private"], true) {
		t.Errorf("the private download is listed as %v, want it private", row)
	}
	if row := byName[downloads.Stuck.Name]; acctest.Str(row["message"]) == "" {
		t.Errorf("the download whose tracker is gone is listed as %v, want what went wrong", row)
	}

	if got := suite.Call(t, "download_list", map[string]any{"label": testenv.Label, "name": "ALPHA"}); acctest.NumOr0(got["total"]) != 1 {
		t.Errorf("download_list of the label and a name = %v, want alpha alone", got)
	}
	if msg := suite.CallErr(t, "download_list", map[string]any{"view": "nosuchview"}); !strings.Contains(msg, `no view "nosuchview"`) {
		t.Errorf("download_list of a view rTorrent lacks = %q", msg)
	}
}

// download_get shows a download with its trackers and peers, and file_list its files; a hash rTorrent does not hold is said to be one.
func TestDownloadGetAndFilesShowOneDownload(t *testing.T) {
	got := suite.Call(t, "download_get", map[string]any{"hash": strings.ToLower(downloads.Leeching.Hash)})
	if got["hash"] != downloads.Leeching.Hash || got["state"] != "downloading" || acctest.NumOr0(got["files"]) != 1 {
		t.Errorf("download_get of the download being fetched = %v", got)
	}
	peers := acctest.Rows(t, got["peers"], "peers")
	if len(peers) != 1 || acctest.NumOr0(peers[0]["port"]) != 50001 {
		t.Errorf("download_get's peers = %v, want the seeder", peers)
	}
	trackers := acctest.Rows(t, got["trackers"], "trackers")
	if len(trackers) != 1 || !strings.HasSuffix(acctest.Str(trackers[0]["url"]), "/announce") || acctest.NumOr0(trackers[0]["answered"]) < 1 {
		t.Errorf("download_get's trackers = %v, want the one that answered", trackers)
	}

	stuck := suite.Call(t, "download_get", map[string]any{"hash": downloads.Stuck.Hash})
	// an older rTorrent has no command for what a tracker last said, so there only that it failed is shown
	if trackers := acctest.Rows(t, stuck["trackers"], "trackers"); len(trackers) != 1 || acctest.NumOr0(trackers[0]["failed"]) < 1 || (acctest.Str(trackers[0]["message"]) == "") == offers(t, "t.error_message") {
		t.Errorf("download_get's trackers of the download whose tracker is gone = %v, want it failed, and why where rTorrent says", trackers)
	}

	files := suite.Call(t, "file_list", map[string]any{"hash": downloads.Private.Hash})
	rows := acctest.Rows(t, files["files"], "files")
	if len(rows) != 3 || rows[0]["path"] != "one.bin" || rows[0]["percent_done"] != float64(100) || rows[0]["priority"] != "normal" {
		t.Errorf("file_list of the folder = %v, want its three files, all here", rows)
	}
	if got := suite.Call(t, "file_list", map[string]any{"hash": downloads.Private.Hash, "path": "TWO"}); acctest.NumOr0(got["total"]) != 1 {
		t.Errorf("file_list narrowed to two = %v", got)
	}

	for _, tool := range []string{"download_get", "file_list"} {
		if msg := suite.CallErr(t, tool, map[string]any{"hash": strings.Repeat("0", 40)}); !strings.Contains(msg, "rTorrent holds no download") {
			t.Errorf("%s of a download rTorrent does not hold = %q", tool, msg)
		}
	}
}

// label_list counts the made-up downloads under the label they all carry.
func TestLabelListCountsTheMadeUpDownloads(t *testing.T) {
	for _, l := range acctest.Rows(t, suite.Call(t, "label_list", nil)["labels"], "labels") {
		if l["label"] != testenv.Label {
			continue
		}
		if l["downloads"] != float64(5) || acctest.Object(t, l["by_state"], "by_state")["seeding"] != float64(2) {
			t.Errorf("the made-up downloads' label = %v, want five, two of them seeding", l)
		}

		return
	}
	t.Errorf("label_list has no label %s", testenv.Label)
}
