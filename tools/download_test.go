package tools

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// made is a made-up download whose every command download_list and download_get send has an answer, those given in over changed.
func made(hash, name string, over map[string]any) rtorrenttest.Download {
	fields := map[string]any{
		"d.hash": hash, "d.name": name, "d.state": 1, "d.is_active": 1, "d.hashing": 0, "d.complete": 1,
		"d.size_bytes": 1 << 20, "d.completed_bytes": 1 << 20, "d.down.rate": 0, "d.up.rate": 2048, "d.up.total": 3 << 20, "d.ratio": 3000,
		"d.custom1": "linux", "d.directory": "/data/" + name, "d.peers_connected": 2, "d.peers_complete": 1, "d.is_private": 0, "d.priority": 2,
		"d.message": "", "d.load_date": 1797993946, "d.timestamp.started": 1797993950, "d.timestamp.finished": 1797994000, "d.creation_date": 0,
		"d.size_files": 2, "d.chunk_size": 262144, "d.base_path": "/data/" + name, "d.loaded_file": "/session/" + hash + ".torrent", "d.views": []string{"main", "seeding"},
		"d.throttle_name": "", "d.custom.items": map[string]any{"seen": "yes"}, "d.is_open": 1, "d.is_multi_file": 1, "d.left_bytes": 0, "d.hashing_failed": 0,
		"d.is_meta": 0,
	}
	maps.Copy(fields, over)

	return rtorrenttest.Download{
		Hash:   hash,
		Views:  []string{"seeding"},
		Fields: fields,
		Files: []map[string]any{
			{"f.path": "disc/one.iso", "f.size_bytes": 3 << 19, "f.completed_chunks": 3, "f.size_chunks": 3, "f.priority": 1},
			{"f.path": "README.txt", "f.size_bytes": 1 << 19, "f.completed_chunks": 1, "f.size_chunks": 2, "f.priority": 0},
		},
		Trackers: []map[string]any{
			{"t.url": "https://tracker.example.net/announce", "t.is_enabled": 1, "t.success_counter": 4, "t.failed_counter": 0, "t.scrape_complete": 12, "t.scrape_incomplete": 3, "t.success_time_last": 1797994100, "t.error_message": ""},
		},
		Peers: []map[string]any{
			{"p.id": "2D6C74", "p.address": "192.0.2.7", "p.port": 51413, "p.client_version": "Transmission 4.0", "p.completed_percent": 40, "p.down_rate": 0, "p.up_rate": 2048, "p.is_incoming": 1, "p.is_encrypted": 0},
		},
	}
}

const (
	hashA = "0123456789ABCDEF0123456789ABCDEF01234567"
	hashB = "89ABCDEF0123456789ABCDEF0123456789ABCDEF"
	hashC = "FEDCBA9876543210FEDCBA9876543210FEDCBA98"
)

// Each download is listed in the state its answers make, by name, with its rate, share and times as a person reads them.
func TestDownloadListSaysWhatStateEachDownloadIsIn(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	for _, d := range []rtorrenttest.Download{
		made(hashA, "seeding.iso", nil),
		made(hashB, "Fetching.iso", map[string]any{"d.complete": 0, "d.completed_bytes": 1 << 18, "d.down.rate": 4096, "d.priority": 3, "d.custom1": "", "d.is_private": 1}),
		made(hashC, "paused.iso", map[string]any{"d.is_active": 0, "d.message": "Tracker: [Couldn't connect to server]"}),
		made("1111111111111111111111111111111111111111", "stopped.iso", map[string]any{"d.state": 0, "d.is_active": 0, "d.priority": 0}),
		made("2222222222222222222222222222222222222222", "checking.iso", map[string]any{"d.hashing": 1, "d.priority": 7}),
	} {
		rt.Add(d)
	}

	got := s.Call(t, "download_list", nil)
	rows := acctest.Rows(t, got["downloads"], "downloads")
	names, states := make([]string, 0, len(rows)), make([]string, 0, len(rows))
	for _, row := range rows {
		names, states = append(names, acctest.Str(row["name"])), append(states, acctest.Str(row["state"]))
	}
	if strings.Join(names, " ") != "checking.iso Fetching.iso paused.iso seeding.iso stopped.iso" || strings.Join(states, " ") != "checking downloading paused seeding stopped" {
		t.Errorf("listed %v as %v, want them by name in their states", names, states)
	}

	seeding, fetching := rows[3], rows[1]
	if seeding["ratio"] != float64(3) || seeding["percent_done"] != float64(100) || seeding["label"] != "linux" || seeding["added"] != "2026-12-23T02:45:46Z" || seeding["priority"] != "normal" || seeding["created"] != nil {
		t.Errorf("the seeding download is listed as %v", seeding)
	}
	if fetching["percent_done"] != float64(25) || fetching["priority"] != "high" || fetching["label"] != "" || !acctest.IsBool(fetching["private"], true) || fetching["down_rate"] != float64(4096) {
		t.Errorf("the download being fetched is listed as %v", fetching)
	}
	if rows[0]["priority"] != "7" || rows[4]["priority"] != "off" || !strings.Contains(acctest.Str(rows[2]["message"]), "Couldn't connect") {
		t.Errorf("listed %v", rows)
	}

	// what is asked of each download is asked in one request for all of them
	if calls := rt.Calls(); len(calls) != 1 || calls[0].Method != "d.multicall2" || calls[0].Params[1] != "main" {
		t.Errorf("sent %v, want one d.multicall2 of main", calls)
	}
}

// A view, a label and part of a name each narrow the list, and it comes a page at a time.
func TestDownloadListIsNarrowedAndPaged(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha.iso", nil))
	rt.Add(made(hashB, "bravo.iso", map[string]any{"d.custom1": "other"}))
	rt.Add(rtorrenttest.Download{Hash: hashC, Fields: made(hashC, "charlie.iso", nil).Fields})
	rt.Views("empty")

	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"view": "seeding"}, "alpha.iso bravo.iso"},
		{map[string]any{"view": "empty"}, ""},
		{map[string]any{"label": "linux"}, "alpha.iso charlie.iso"},
		{map[string]any{"name": "AVO"}, "bravo.iso"},
		{map[string]any{"limit": 2}, "alpha.iso bravo.iso"},
		{map[string]any{"limit": 2, "offset": 2}, "charlie.iso"},
	} {
		got := s.Call(t, "download_list", c.args)
		var names []string
		for _, row := range acctest.Rows(t, got["downloads"], "downloads") {
			names = append(names, acctest.Str(row["name"]))
		}
		if strings.Join(names, " ") != c.want {
			t.Errorf("download_list %v = %v, want %s", c.args, names, c.want)
		}
	}
	if got := s.Call(t, "download_list", map[string]any{"limit": 2}); got["next_offset"] != float64(2) || got["total"] != float64(3) {
		t.Errorf("the first page says %v of what follows", got)
	}

	if msg := s.CallErr(t, "download_list", map[string]any{"view": "nosuchview"}); !strings.Contains(msg, `rTorrent has no view "nosuchview"`) {
		t.Errorf("a view rTorrent lacks = %q", msg)
	}
}

// One download is shown with its trackers and peers, asked of it by its hash in any case.
func TestDownloadGetShowsTheDownloadItsTrackersAndPeers(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha.iso", map[string]any{"d.creation_date": 1797990000}))

	got := s.Call(t, "download_get", map[string]any{"hash": strings.ToLower(hashA)})
	if got["hash"] != hashA || got["state"] != "seeding" || got["files"] != float64(2) || got["chunk_bytes"] != float64(262144) || got["path"] != "/data/alpha.iso" || got["created"] != "2026-12-23T01:40:00Z" {
		t.Errorf("download_get = %v", got)
	}
	if views := acctest.Strs(t, got["views"], "views"); strings.Join(views, " ") != "main seeding" {
		t.Errorf("views = %v", views)
	}
	trackers := acctest.Rows(t, got["trackers"], "trackers")
	if len(trackers) != 1 || trackers[0]["seeders"] != float64(12) || trackers[0]["leechers"] != float64(3) || trackers[0]["last_answer"] != "2026-12-23T02:48:20Z" || !acctest.IsBool(trackers[0]["enabled"], true) {
		t.Errorf("trackers = %v", trackers)
	}
	peers := acctest.Rows(t, got["peers"], "peers")
	if acctest.Object(t, got["custom"], "custom")["seen"] != "yes" || got["throttle"] != nil || trackers[0]["index"] != float64(0) {
		t.Errorf("download_get = %v", got)
	}
	if len(peers) != 1 || peers[0]["id"] != "2D6C74" || peers[0]["address"] != "192.0.2.7" || peers[0]["client"] != "Transmission 4.0" || !acctest.IsBool(peers[0]["incoming"], true) || peers[0]["encrypted"] != nil {
		t.Errorf("peers = %v", peers)
	}

	if msg := s.CallErr(t, "download_get", map[string]any{"hash": hashB}); !strings.Contains(msg, "rTorrent holds no download "+hashB) {
		t.Errorf("a download rTorrent does not hold = %q", msg)
	}
}

// An rTorrent older than the tools were made for has no command for what a tracker last said: a download's trackers are shown all the same,
// without it, and it is asked for once only.
func TestDownloadGetShowsTrackersOnAnOlderRTorrent(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Without("t.error_message")
	rt.Add(made(hashA, "alpha.iso", nil))

	for range 2 {
		trackers := acctest.Rows(t, s.Call(t, "download_get", map[string]any{"hash": hashA})["trackers"], "trackers")
		if len(trackers) != 1 || trackers[0]["seeders"] != float64(12) || trackers[0]["message"] != nil || trackers[0]["last_answer"] != "2026-12-23T02:48:20Z" {
			t.Errorf("trackers on an older rTorrent = %v", trackers)
		}
	}
	if n := ran(rt, "t.multicall"); n != 3 {
		t.Errorf("the trackers were asked %d times over two calls, want 3: once with what rTorrent lacks, then without", n)
	}
}

// magnetFile writes the file rTorrent keeps a magnet link in, in a session folder, as rTorrent writes one.
func magnetFile(t *testing.T, session, hash, link string) {
	t.Helper()

	body := fmt.Sprintf("d10:magnet-uri%d:%s22:rtorrent_meta_downloadd8:commandsle9:print_logi0e5:starti1eee", len(link), link)
	if err := os.WriteFile(filepath.Join(session, hash+".torrent"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A magnet link whose torrent has not come is listed by the name its link gives, read once from the file rTorrent keeps the link in, and by its
// hash where the link gives none or cannot be read.
func TestAMagnetIsListedByTheNameItsLinkGives(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	runsShell(t, rt)
	session := t.TempDir()
	rt.Answer("session.path", session+"/")
	magnet := func(hash string) rtorrenttest.Download {
		return made(hash, hash+".meta", map[string]any{"d.is_meta": 1, "d.complete": 0, "d.size_bytes": 1, "d.completed_bytes": 0, "d.directory": session})
	}
	rt.Add(magnet(hashA))
	rt.Add(magnet(hashB))
	rt.Add(made(hashC, "torrent.iso", nil))
	magnetFile(t, session, hashA, "magnet:?xt=urn:btih:"+hashA+"&dn=The+Made+Up+Film+%282020%29+1080p&tr=http%3A%2F%2Ftracker.example.net%2Fannounce")
	magnetFile(t, session, hashB, "magnet:?xt=urn:btih:"+hashB)

	for range 2 {
		rows := acctest.Rows(t, s.Call(t, "download_list", nil)["downloads"], "downloads")
		if len(rows) != 3 || rows[0]["name"] != hashB+".meta" || rows[1]["name"] != "The Made Up Film (2020) 1080p" || !acctest.IsBool(rows[1]["magnet"], true) || rows[2]["magnet"] != nil {
			t.Errorf("listed %v", rows)
		}
	}
	if n := ran(rt, "execute.capture_nothrow"); n != 1 {
		t.Errorf("the links were read %d times over two lists, want once", n)
	}
	if rows := acctest.Rows(t, s.Call(t, "download_list", map[string]any{"name": "made up"})["downloads"], "downloads"); len(rows) != 1 || rows[0]["hash"] != hashA {
		t.Errorf("a magnet found by its link's name = %v", rows)
	}
	if got := s.Call(t, "download_get", map[string]any{"hash": hashA}); got["name"] != "The Made Up Film (2020) 1080p" {
		t.Errorf("download_get of a magnet = %v", got)
	}

	// a caller rTorrent does not trust is run no program, so the link is not read and the hash stands
	rt2, s2 := standIn(t)
	rt2.Answer("session.path", session)
	rt2.Refuse("execute.capture_nothrow", rtorrenttest.ErrUntrusted)
	rt2.Add(magnet(hashA))
	if rows := acctest.Rows(t, s2.Call(t, "download_list", nil)["downloads"], "downloads"); len(rows) != 1 || rows[0]["name"] != hashA+".meta" {
		t.Errorf("a magnet whose link could not be read is listed as %v", rows)
	}
}
