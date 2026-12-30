package tools

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// orphanFolders makes a folder downloads are fetched to and one finished ones are moved to, each with data a download owns and data none does,
// and a stand-in rTorrent whose action on finished downloads moves them to the second.
func orphanFolders(t *testing.T) (rt *rtorrenttest.Server, s *acctest.Suite, fetch, done string) {
	t.Helper()

	rt, s = standIn(t)
	runsShell(t, rt)
	root := t.TempDir()
	fetch, done = filepath.Join(root, "fetch"), filepath.Join(root, "done")
	for _, dir := range []string{"fetch/owned-folder", "fetch/left-behind", "fetch/sub/deep", "fetch/session", "done/kept-folder", "done/waiting"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// an older rTorrent keeps a magnet link's own file in the download folder, and keeps it once the link's torrent has come
	for name, size := range map[string]int{
		"fetch/0000000000000000000000000000000000000001.meta": 0, "fetch/0000000000000000000000000000000000000099.meta": 0,
		"fetch/owned-single.mkv": 10, "fetch/owned-folder/one.bin": 10, "fetch/left-behind/film.mkv": 256 << 10, "fetch/stray.nfo": 10, "fetch/.hidden": 10,
		"fetch/0000000000000000000000000000000000000008.meta": 0, "done/kept-folder/one.bin": 10, "done/waiting/film.mkv": 512 << 10, "done/copied.mkv": 10,
	} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rt.Answer("session.path", filepath.Join(fetch, "session")+"/")
	rt.Answer("directory.default", fetch+"/")
	rt.Answer("method.get", map[string]any{
		"move_done":  "d.directory.set=" + done + "/;execute=mv,-u,$d.base_path=," + done + "/",
		"tell":       "execute=/usr/local/bin/tell.sh,$d.name=",
		"move_gone":  "execute=mv,-u,$d.base_path=," + filepath.Join(root, "gone") + "/$d.custom1=",
		"!_download": []any{[]any{"view.set_visible", "complete"}},
	})

	single := func(n int, name, dir string, over map[string]any) rtorrenttest.Download {
		fields := map[string]any{"d.is_multi_file": 0, "d.directory": dir}
		maps.Copy(fields, over)

		return auditMade(n, name, fields)
	}
	for _, d := range []rtorrenttest.Download{
		single(1, "owned-single.mkv", fetch, nil),
		auditMade(2, "owned-folder", map[string]any{"d.directory": filepath.Join(fetch, "owned-folder")}),
		auditMade(3, "deep", map[string]any{"d.directory": filepath.Join(fetch, "sub", "deep")}),
		single(4, "gone.mkv", fetch, map[string]any{"d.completed_bytes": 1 << 19}),
		single(5, "not-yet.mkv", fetch, map[string]any{"d.complete": 0, "d.completed_bytes": 0, "d.state": 0}),
		single(6, "0000000000000000000000000000000000000006.meta", filepath.Join(fetch, "session"), map[string]any{"d.is_meta": 1, "d.complete": 0}),
		single(7, "elsewhere.mkv", filepath.Join(root, "elsewhere"), nil),
		single(8, "0000000000000000000000000000000000000008.meta", fetch, map[string]any{"d.is_meta": 1, "d.complete": 0}),
		auditMade(9, "kept-folder", map[string]any{"d.directory": filepath.Join(done, "kept-folder")}),
	} {
		rt.Add(d)
	}

	return rt, s, fetch, done
}

// audit_orphans finds what no download owns where downloads are fetched to, and says where else data is kept without looking there. What a
// download keeps, a folder above one, the session folder, the file rTorrent keeps for a magnet link and a download with nothing fetched yet are
// left, and a download with data fetched that is not there is found.
func TestAuditOrphansFindsDataNoDownloadOwns(t *testing.T) {
	t.Parallel()

	rt, s, fetch, done := orphanFolders(t)
	root := filepath.Dir(fetch)
	const stale = "/0000000000000000000000000000000000000099.meta"

	got, out := found(t, s, "audit_orphans", nil)
	want := "critical data_missing gone.mkv; notice no_download " + fetch + "/.hidden; notice no_download " + fetch + stale + "; notice no_download " + fetch + "/left-behind; notice no_download " + fetch + "/stray.nfo"
	if strings.Join(got, "; ") != want || out["checked"] != float64(10) {
		t.Errorf("audit_orphans found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		detail := acctest.Str(f["detail"])
		switch f["name"] {
		case "gone.mkv":
			if !strings.Contains(detail, "rTorrent holds 50% of gone.mkv as fetched, and nothing is at "+fetch+"/gone.mkv") {
				t.Errorf("the download whose data is gone is said as %q", detail)
			}
		case fetch + "/left-behind":
			if acctest.NumOr0(f["size_bytes"]) < 256<<10 || !strings.Contains(detail, "the folder "+fetch+"/left-behind is in "+fetch+", where downloads are fetched to") || !strings.Contains(detail, "on disk") {
				t.Errorf("the folder left behind is found as %v", f)
			}
		}
	}
	if acctest.NumOr0(out["fetching_bytes"]) < 256<<10 || out["finished_bytes"] != float64(0) || out["size_bytes"] != out["fetching_bytes"] {
		t.Errorf("what no download owns holds %v where downloads are fetched to and %v where finished ones go, %v together", out["fetching_bytes"], out["finished_bytes"], out["size_bytes"])
	}
	if looked := acctest.Rows(t, out["looked_in"], "looked_in"); len(looked) != 1 || looked[0]["folder"] != fetch || looked[0]["holds"] != "fetching" || looked[0]["why"] != "rTorrent's download folder" {
		t.Errorf("audit_orphans looked in %v", looked)
	}
	// where finished downloads are moved to is said, and not looked in
	if moved := acctest.Strs(t, out["moved_to"], "moved_to"); strings.Join(moved, " ") != done+" "+root+"/gone" {
		t.Errorf("finished downloads are said to be moved to %v", moved)
	}
	if kept := acctest.Rows(t, out["kept_elsewhere"], "kept_elsewhere"); len(kept) != 3 || kept[0]["folder"] != done || kept[1]["folder"] != root+"/elsewhere" || kept[2]["folder"] != fetch+"/sub" || kept[0]["downloads"] != float64(1) {
		t.Errorf("downloads are said to keep data elsewhere in %v", kept)
	}

	// a folder finished downloads are moved to is looked in when it is named, and what is there is said apart
	got, out = found(t, s, "audit_orphans", map[string]any{"finished_folders": []string{done}})
	want = strings.Replace(want, "; notice", "; notice no_download_finished "+done+"/copied.mkv; notice no_download_finished "+done+"/waiting; notice", 1)
	if strings.Join(got, "; ") != want || out["moved_to"] == nil || len(acctest.Rows(t, out["looked_in"], "looked_in")) != 2 {
		t.Errorf("audit_orphans with the folder finished downloads go to found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if detail := acctest.Str(f["detail"]); f["name"] == done+"/waiting" && (acctest.NumOr0(f["size_bytes"]) < 512<<10 || !strings.Contains(detail, "is in "+done+", where finished downloads are moved to") || !strings.Contains(detail, "only when finished is given")) {
			t.Errorf("the folder waiting where finished downloads go is found as %v", f)
		}
	}
	if fetching, finished := acctest.NumOr0(out["fetching_bytes"]), acctest.NumOr0(out["finished_bytes"]); fetching < 256<<10 || finished < 512<<10 || acctest.NumOr0(out["size_bytes"]) != fetching+finished {
		t.Errorf("what no download owns holds %v where downloads are fetched to and %v where finished ones go, %v together", out["fetching_bytes"], out["finished_bytes"], out["size_bytes"])
	}

	// folders that are named are looked in, in place of rTorrent's own, each as the kind it is named as; one that is not there is said, and one
	// not named by its whole path, or the whole machine, refused
	got, out = found(t, s, "audit_orphans", map[string]any{"folders": []string{done}, "finished_folders": []string{filepath.Join(fetch, "left-behind"), filepath.Join(root, "nowhere")}})
	if want := "warning no_such_folder " + root + "/nowhere; notice no_download " + done + "/copied.mkv; notice no_download " + done + "/waiting; notice no_download_finished " + fetch + "/left-behind/film.mkv"; strings.Join(got, "; ") != want {
		t.Errorf("audit_orphans of folders named found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	if got, _ := found(t, s, "audit_orphans", map[string]any{"folders": []string{filepath.Join(fetch, "owned-folder")}}); len(got) != 0 {
		t.Errorf("a download's own folder holds %v that no download owns, want nothing", got)
	}
	for want, folders := range map[string]string{`"fetch" is not a folder to look in`: "fetch", "/ is not a folder to look in": "//"} {
		if msg := s.CallErr(t, "audit_orphans", map[string]any{"finished_folders": []string{folders}}); !strings.Contains(msg, want) {
			t.Errorf("audit_orphans of the folder %s = %q", folders, msg)
		}
	}

	// with no folder to look in there is nothing looked at, a size rTorrent would not measure is said, and a caller rTorrent does not trust is
	// told why it cannot look
	rt.Answer("directory.default", "")
	if got, none := found(t, s, "audit_orphans", nil); len(got) != 0 || none["checked"] != float64(0) || len(acctest.Rows(t, none["looked_in"], "looked_in")) != 0 {
		t.Errorf("audit_orphans with no download folder found %v (%v)", got, none)
	}
	rt.Answer("directory.default", fetch)
	rt.Handle("execute.capture_nothrow", func(params []any) (any, error) {
		if strings.Contains(fmt.Sprint(params[3]), "du -sk") {
			return nil, &rtorrenttest.Fault{Code: -500, Message: "Too many arguments."}
		}

		return "file\t" + fetch + "/stray.nfo\n\nrc=0", nil
	})
	_, out = found(t, s, "audit_orphans", nil)
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		if detail := acctest.Str(f["detail"]); f["check"] == "no_download" && (!strings.Contains(detail, "its size could not be measured, as ") || !strings.Contains(detail, "Too many arguments")) {
			t.Errorf("a size rTorrent would not measure is said as %v", f)
		}
	}
	if by := acctest.Object(t, out["by_check"], "by_check"); by["no_download"] != float64(1) {
		t.Errorf("with a size rTorrent would not measure, audit_orphans counts %v", by)
	}
	rt.Refuse("execute.capture_nothrow", rtorrenttest.ErrUntrusted)
	if msg := s.CallErr(t, "audit_orphans", nil); !strings.Contains(msg, "rTorrent runs no program for a caller it does not trust") {
		t.Errorf("audit_orphans for a caller rTorrent does not trust = %q", msg)
	}
}

// More paths than rTorrent gives one program are measured over several runs.
func TestSizesAreMeasuredAFewPathsAtATime(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("session.path", "/session")
	rt.Answer("directory.default", "/data")
	rt.Answer("method.get", map[string]any{})
	var most int
	shellAnswers(rt, func(args []string) string {
		most = max(most, len(args))
		var out strings.Builder
		for i := range 250 {
			if len(args) == 1 {
				fmt.Fprintf(&out, "file\t/data/left-%03d\n", i)
			} else if p := fmt.Sprintf("/data/left-%03d", i); slices.Contains(args, p) {
				fmt.Fprintf(&out, "4\t%s\n", p)
			}
		}

		return out.String() + "\nrc=0"
	})

	_, out := found(t, s, "audit_orphans", map[string]any{"limit": 500})
	if out["size_bytes"] != float64(250*4096) || len(acctest.Rows(t, out["findings"], "findings")) != 250 || most > 101 || ran(rt, "execute.capture_nothrow") != 4 {
		t.Errorf("250 paths were measured as %v in all, at most %d given to a run, over %d runs", out["size_bytes"], most, ran(rt, "execute.capture_nothrow"))
	}
}

// The folder finished downloads are moved to is read from an action that moves them, and from no other.
func TestTheFolderFinishedDownloadsAreMovedToIsReadFromAnAction(t *testing.T) {
	t.Parallel()

	for command, want := range map[string]string{
		"d.directory.set=/data/done/;execute=mv,-u,$d.base_path=,/data/done/":                    "/data/done",
		`execute={mv,-u,$d.base_path=,"/data/done/$d.custom1="}`:                                 "/data/done",
		"execute=/bin/mv,$d.base_path=,/mnt/done":                                                "/mnt/done",
		"execute=rsync,-a,$d.base_path=,/backup;execute=cp,x,/data/copies":                       "/backup /data/copies",
		"execute=/usr/local/bin/tell.sh,/data/done":                                              "",
		"execute={sh,-c,/usr/bin/php /var/www/rutorrent/plugins/autotools/move.php $d.hash= cp}": "",
		"d.stop=":                    "",
		"execute=mv,$d.base_path=,/": "",
	} {
		if got := strings.Join(movedTo(command), " "); got != want {
			t.Errorf("movedTo(%q) = %q, want %q", command, got, want)
		}
	}
	if got := movedTo([]any{[]any{"d.directory.set", "/data/done"}, []any{"execute", "mv", "-u", []any{"d.base_path"}, "/data/done"}}); strings.Join(got, " ") != "/data/done" {
		t.Errorf("movedTo of commands rTorrent read from its config = %v", got)
	}
}

// orphan_remove deletes only what audit_orphans finds, by the paths it names, and what is where finished downloads are moved to only when told;
// without confirm it deletes nothing and says what would go.
func TestOrphanRemoveDeletesOnlyWhatNoDownloadOwns(t *testing.T) {
	t.Parallel()

	_, s, fetch, done := orphanFolders(t)
	exists := func(p string) bool {
		_, err := os.Lstat(p)

		return err == nil
	}

	for want, args := range map[string]map[string]any{
		"paths":                        {"confirm": true},
		"/ is not a folder to look in": {"paths": []string{"/"}, "confirm": true},
		fetch + "/0000000000000000000000000000000000000001.meta is not deleted: audit_orphans": {"paths": []string{fetch + "/0000000000000000000000000000000000000001.meta"}, "confirm": true},
		done + "/waiting is not deleted: audit_orphans":                                        {"paths": []string{done + "/waiting"}, "finished": true, "confirm": true},
		`"stray.nfo" is not a folder to look in`:                                               {"paths": []string{"stray.nfo"}, "confirm": true},
		fetch + "/owned-single.mkv is not deleted: audit_orphans":                              {"paths": []string{fetch + "/owned-single.mkv"}, "confirm": true},
		fetch + "/owned-folder/one.bin is not deleted: audit_orphans":                          {"paths": []string{fetch + "/owned-folder/one.bin"}, "confirm": true},
		fetch + "/sub is not deleted: audit_orphans":                                           {"paths": []string{fetch + "/sub"}, "confirm": true},
		fetch + "/session is not deleted: audit_orphans":                                       {"paths": []string{fetch + "/session"}, "confirm": true},
		fetch + " is not deleted: audit_orphans":                                               {"paths": []string{fetch}, "confirm": true},
		done + "/kept-folder is not deleted: audit_orphans":                                    {"paths": []string{done + "/kept-folder"}, "finished_folders": []string{done}, "finished": true, "confirm": true},
		"where finished downloads are moved to, so it may be waiting":                          {"paths": []string{fetch + "/stray.nfo", done + "/waiting"}, "finished_folders": []string{done}, "confirm": true},
		fetch + "/left-behind/film.mkv is not deleted: audit_orphans":                          {"paths": []string{fetch + "/left-behind/film.mkv"}, "confirm": true},
	} {
		if msg := s.CallErr(t, "orphan_remove", args); !strings.Contains(msg, want) {
			t.Errorf("orphan_remove %v = %q, want it to say %q", args, msg, want)
		}
	}
	for _, kept := range []string{fetch + "/stray.nfo", fetch + "/owned-single.mkv", fetch + "/session", done + "/waiting", done + "/kept-folder/one.bin"} {
		if !exists(kept) {
			t.Fatalf("%s went with a removal that was refused", kept)
		}
	}

	got := s.Call(t, "orphan_remove", map[string]any{"paths": []string{fetch + "/left-behind/", fetch + "/stray.nfo"}})
	if would := acctest.Strs(t, got["would_go"], "would_go"); len(would) != 2 || !strings.HasPrefix(would[0], "the folder "+fetch+"/left-behind, ") || acctest.IsBool(got["removed"], true) || acctest.NumOr0(got["size_bytes"]) < 256<<10 || !exists(fetch+"/left-behind") {
		t.Errorf("orphan_remove without confirm = %v", got)
	}
	got = s.Call(t, "orphan_remove", map[string]any{"paths": []string{fetch + "/left-behind", fetch + "/stray.nfo"}, "confirm": true})
	if !acctest.IsBool(got["removed"], true) || got["would_go"] != nil || exists(fetch+"/left-behind") || exists(fetch+"/stray.nfo") || !exists(fetch+"/.hidden") || !exists(fetch+"/owned-single.mkv") {
		t.Errorf("orphan_remove with confirm = %v", got)
	}
	got = s.Call(t, "orphan_remove", map[string]any{"paths": []string{done + "/waiting"}, "finished_folders": []string{done}, "finished": true, "confirm": true})
	if !acctest.IsBool(got["removed"], true) || exists(done+"/waiting") || !exists(done+"/copied.mkv") || !exists(done+"/kept-folder/one.bin") {
		t.Errorf("orphan_remove of what is where finished downloads go, with finished = %v", got)
	}

	// what was found with folders given is deleted with the same given
	if msg := s.CallErr(t, "orphan_remove", map[string]any{"paths": []string{done + "/kept-folder/one.bin"}, "finished_folders": []string{done + "/kept-folder"}, "finished": true, "confirm": true}); !strings.Contains(msg, "is not deleted: audit_orphans") {
		t.Errorf("a download's own file, with its folder given = %q", msg)
	}
	if got := s.Call(t, "orphan_remove", map[string]any{"paths": []string{done + "/copied.mkv"}, "folders": []string{done}, "confirm": true}); !acctest.IsBool(got["removed"], true) || exists(done+"/copied.mkv") {
		t.Errorf("orphan_remove with the folder given as one downloads are fetched to = %v", got)
	}
}

// A delete that outlasts the wait is left to finish and named as still going; one that left something behind without going on failed, and when
// rTorrent does not answer the delete may be going on all the same.
func TestOrphanRemoveSaysWhatIsStillBeingDeleted(t *testing.T) {
	t.Parallel()

	rt, s, fetch, _ := orphanFolders(t)
	deletes := func(answer func() (any, error)) {
		rt.Handle("execute.capture_nothrow", func(params []any) (any, error) {
			if strings.Contains(fmt.Sprint(params[3]), "rm -rf") {
				return answer()
			}

			return ranShell(t, params), nil
		})
	}
	args := map[string]any{"paths": []string{fetch + "/left-behind", fetch + "/stray.nfo"}, "confirm": true}

	deletes(func() (any, error) { return "running\nleft\t" + fetch + "/left-behind\n\nrc=0", nil })
	got := s.Call(t, "orphan_remove", args)
	if going := acctest.Strs(t, got["still_deleting"], "still_deleting"); !acctest.IsBool(got["removed"], true) || strings.Join(going, " ") != fetch+"/left-behind" || !strings.Contains(acctest.Str(got["note"]), "1 of 2 were still being deleted") {
		t.Errorf("orphan_remove with a delete that outlasts the wait = %v", got)
	}

	deletes(func() (any, error) { return "left\t" + fetch + "/stray.nfo\n\nrc=0", nil })
	if msg := s.CallErr(t, "orphan_remove", args); !strings.Contains(msg, "1 of 2 were not deleted, and are still there: "+fetch+"/stray.nfo") {
		t.Errorf("orphan_remove with a delete that failed = %q", msg)
	}

	deletes(func() (any, error) { return nil, &rtorrenttest.Fault{Code: -500, Message: "timeout awaiting response"} })
	if msg := s.CallErr(t, "orphan_remove", args); !strings.Contains(msg, "timeout awaiting response") || !strings.Contains(msg, "may still be going on its machine, so audit_orphans says what is left") || strings.Contains(msg, "was not") {
		t.Errorf("orphan_remove when rTorrent does not answer = %q", msg)
	}
}
