package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// audit_orphans sets what is on disk beside what rTorrent holds. rTorrent has no command that lists a folder, so its machine is asked with a
// program, as moving and removing data are: a caller rTorrent does not trust is refused.
//
// Two kinds of folder are told apart. What no download owns where downloads are fetched to is most likely left by one removed part way. The same
// where finished downloads are moved to is how a download removed with its data kept is left, as one waiting to be copied elsewhere, so it is
// said apart and orphan_remove leaves it unless told.

// listFoldersScript prints what is in each folder it is given, a line each: what it is, a tab, and its path. A folder that is not there is one
// line, "none".
const listFoldersScript = `for d in "$@"; do
	if [ ! -d "$d" ]; then printf 'none\t%s\n' "$d"; continue; fi
	for e in "$d"/* "$d"/.[!.]* "$d"/..?*; do
		if [ -L "$e" ]; then printf 'link\t%s\n' "$e"; elif [ -d "$e" ]; then printf 'folder\t%s\n' "$e"; elif [ -e "$e" ]; then printf 'file\t%s\n' "$e"; fi
	done;
done`

// sizeScript prints how much each path it is given after the first holds on disk, in KiB, a tab and the path. rTorrent does nothing else while it
// runs, so it is stopped after as many seconds as it is first given, and what it had not reached by then has no line.
const sizeScript = `t=$1; shift
du -sk -- "$@" 2>/dev/null &
p=$!
( sleep "$t"; kill "$p" ) > /dev/null 2>&1 &
k=$!
wait "$p"
kill "$k" > /dev/null 2>&1
true`

// deleteScript deletes each path it is given after the first, and prints "running" if that goes on after as many seconds as it is first given,
// then "left", a tab and the path for each that is still there. A delete still running is left to finish by itself: rTorrent does nothing else
// while a script runs, and stops waiting for an answer long before a large folder is gone.
const deleteScript = `t=$1; shift
rm -rf -- "$@" > /dev/null 2>&1 &
p=$!
trap : TERM
( sleep "$t"; kill -TERM $$ ) > /dev/null 2>&1 &
k=$!
wait "$p"
kill "$k" > /dev/null 2>&1
if kill -0 "$p" 2> /dev/null; then echo running; fi
for f in "$@"; do
	if [ -e "$f" ] || [ -L "$f" ]; then printf 'left\t%s\n' "$f"; fi
done;
true`

const (
	// deletingTime is how long a delete is waited for, over every run, before the rest is left to finish by itself
	deletingTime = 20 * time.Second
	// sizingTime is how long sizes are added up for, over every run, before the rest are left unmeasured
	sizingTime = 10 * time.Second
	// atOnce is how many paths one run of a script is given: rTorrent refuses a program more than about 120 things
	atOnce = 100
	// sizedAtMost is how many paths are measured at all
	sizedAtMost = 2000
)

// onDisk is one thing found in a folder: a file, a folder or a link, and its path.
type onDisk struct {
	kind, path string
}

// within says whether a path is a folder or inside it.
func within(p, folder string) bool {
	return p == folder || strings.HasPrefix(p, strings.TrimSuffix(folder, "/")+"/")
}

// inFolders lists what is in each folder on rTorrent's machine, and names the folders that are not there.
func (r *registry) inFolders(ctx context.Context, folders []string) (found []onDisk, missing []string, err error) {
	for some := range slices.Chunk(folders, atOnce) {
		out, err := r.capture(ctx, listFoldersScript, some...)
		if err != nil {
			return nil, nil, err
		}
		for line := range strings.Lines(out) {
			kind, p, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
			switch {
			case !ok || p == "":
			case kind == "none":
				missing = append(missing, p)
			default:
				found = append(found, onDisk{kind: kind, path: path.Clean(p)})
			}
		}
	}

	return found, missing, nil
}

// sizes is how much each path holds on disk, in bytes, for those measured before time ran out. An error is why the rest were not measured.
func (r *registry) sizes(ctx context.Context, paths []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(paths) > sizedAtMost {
		paths = paths[:sizedAtMost]
	}
	until := time.Now().Add(sizingTime)
	for some := range slices.Chunk(paths, atOnce) {
		left := int(time.Until(until).Seconds())
		if left < 1 {
			break
		}
		said, err := r.capture(ctx, sizeScript, append([]string{strconv.Itoa(left)}, some...)...)
		if err != nil {
			return out, err
		}
		for line := range strings.Lines(said) {
			kib, p, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
			if n, err := strconv.ParseInt(strings.TrimSpace(kib), 10, 64); ok && err == nil {
				out[path.Clean(p)] = n << 10
			}
		}
	}

	return out, nil
}

// fetching and finished are the two kinds of folder audit_orphans looks in: where downloads are fetched to, and where finished ones are moved to.
const (
	fetching = "fetching"
	finished = "finished"
)

// lookedIn is a folder audit_orphans looked in, which kind it is, and how it came to be looked in.
type lookedIn struct {
	Folder string `json:"folder" jsonschema:"the folder, on rTorrent's machine"`
	Holds  string `json:"holds"  jsonschema:"fetching: downloads are fetched into it; finished: finished downloads are moved to it"`
	Why    string `json:"why"    jsonschema:"how it came to be looked in: given, rTorrent's download folder, or the action on finished downloads that names it"`
}

// keptIn is a folder downloads keep their data in that was not looked in.
type keptIn struct {
	Folder    string `json:"folder"    jsonschema:"the folder, on rTorrent's machine"`
	Downloads int    `json:"downloads" jsonschema:"how many downloads keep their data in it"`
}

// keptElsewhereAtMost is how many folders that were not looked in are named.
const keptElsewhereAtMost = 20

// unowned is one thing on disk that no download owns: what it is, where, which kind of folder it is in, and what it holds if that was measured.
type unowned struct {
	onDisk
	in       lookedIn
	bytes    int64
	measured bool
}

// orphans is what orphanAudit found.
type orphans struct {
	findings  *findings
	unowned   []unowned
	looked    []lookedIn
	elsewhere []keptIn
	// movedTo is where rTorrent's own actions move finished downloads, as far as they say, when that was not looked in
	movedTo []string
	// what the unowned data holds, by the kind of folder it is in
	bytes map[string]int64
}

// movers are the programs an action on finished downloads moves or copies their data with.
var movers = []string{"mv", "cp", "rsync", "ln"}

// notData are the folders at the top of a disk that hold a system and never downloads.
var notData = []string{"bin", "sbin", "usr", "etc", "lib", "lib64", "proc", "sys", "dev", "boot", "run"}

// asText is a command as rTorrent holds it, as text: the text it was given, or the commands it read, each a list.
func asText(command any) string {
	if parts, ok := command.([]any); ok {
		texts := make([]string, len(parts))
		for i, part := range parts {
			texts[i] = asText(part)
		}

		return strings.Join(texts, ",")
	}

	return fmt.Sprint(command)
}

// movedTo is the folders an action on finished downloads names, when it moves them: it sets where the download is kept, or runs a program that
// moves or copies. It is a guess from the action's text, so a folder a setting or another command builds is not found.
func movedTo(command any) []string {
	text := asText(command)
	words := strings.FieldsFunc(text, func(c rune) bool { return strings.ContainsRune(" \t\n,;=\"'(){}", c) })
	if !strings.Contains(text, "d.directory.set") && !strings.Contains(text, "d.directory_base.set") && !slices.ContainsFunc(words, func(w string) bool { return slices.Contains(movers, path.Base(w)) }) {
		return nil
	}

	var folders []string
	for _, w := range words {
		// a folder with a download's own name after it, as $d.name=, is the folder
		w, _, _ = strings.Cut(w, "$")
		// a program an action runs, as a script by its path, is no folder
		if !strings.HasSuffix(w, "/") && path.Ext(w) != "" {
			continue
		}
		w = path.Clean(w)
		if !path.IsAbs(w) || w == "/" || slices.Contains(notData, strings.SplitN(w, "/", 3)[1]) || slices.Contains(folders, w) {
			continue
		}
		folders = append(folders, w)
	}

	return folders
}

// foldersGiven is the folders a tool was given to look in, each by its whole path.
func foldersGiven(given []string) ([]string, error) {
	out := make([]string, 0, len(given))
	for _, g := range given {
		g = strings.TrimSpace(g)
		if !path.IsAbs(g) {
			return nil, fmt.Errorf("%q is not a folder to look in: give its whole path on rTorrent's machine, from /", g)
		}
		if g = path.Clean(g); g == "/" {
			return nil, errors.New("/ is not a folder to look in: it is the whole of rTorrent's machine")
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}

	return out, nil
}

// orphanAudit finds what is in the folders downloads are fetched to that no download owns, and downloads with data fetched that is not where
// rTorrent keeps it. It looks in rTorrent's download folder unless folders are given, in a folder finished downloads are moved to only when one is
// given, and never below any.
func (r *registry) orphanAudit(ctx context.Context, fetchingGiven, finishedGiven []string) (*orphans, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}
	var session, fetched string
	if _, err := r.ask(ctx, "", []question{{command: "session.path", into: &session}, {command: "directory.default", into: &fetched}}); err != nil {
		return nil, err
	}
	into, err := foldersGiven(fetchingGiven)
	if err != nil {
		return nil, err
	}
	movedInto, err := foldersGiven(finishedGiven)
	if err != nil {
		return nil, err
	}

	found := &orphans{findings: &findings{}, bytes: map[string]int64{}}
	looks := func(folder, holds, why string) {
		if !slices.ContainsFunc(found.looked, func(l lookedIn) bool { return l.Folder == folder }) {
			found.looked = append(found.looked, lookedIn{Folder: folder, Holds: holds, Why: why})
		}
	}
	for _, folder := range into {
		looks(folder, fetching, "given")
	}
	if len(into) == 0 && fetched != "" {
		looks(path.Clean(fetched), fetching, "rTorrent's download folder")
	}
	for _, folder := range movedInto {
		looks(folder, finished, "given")
	}
	// where rTorrent's own actions move finished downloads is said and not looked in: what is left there is most often meant to be
	actions, _ := r.actionsOn(ctx, []string{"event.download.finished"})
	for _, a := range actions {
		for _, folder := range movedTo(a.Command) {
			if !slices.Contains(found.movedTo, folder) && !slices.ContainsFunc(found.looked, func(l lookedIn) bool { return l.Folder == folder }) {
				found.movedTo = append(found.movedTo, folder)
			}
		}
	}
	if len(found.looked) == 0 {
		return found, nil
	}

	look := make([]string, len(found.looked))
	for i, l := range found.looked {
		look[i] = l.Folder
	}
	entries, missing, err := r.inFolders(ctx, look)
	if err != nil {
		if errors.Is(err, errUntrusted) {
			return nil, fmt.Errorf("a folder on rTorrent's machine is listed by a program there: %w", err)
		}

		return nil, err
	}
	f := found.findings
	for _, folder := range missing {
		f.add(warning, "no_such_folder", "", folder, "rTorrent's machine has no folder %s to look in: it was moved or removed, or its disk is not there", folder)
	}
	// what the downloads own: where each keeps its data, and every folder above that. A magnet link keeps only a file named for its hash, which
	// an older rTorrent puts in the download folder
	owned, above, folderOf, keeps, held := map[string]audited{}, map[string]bool{}, map[string]bool{}, map[string]int{}, map[string]bool{}
	for _, d := range all {
		held[d.hash] = true
		if d.meta != 0 {
			owned[path.Join(path.Clean(d.directory), d.file)] = d
			continue
		}
		p := path.Clean(d.data())
		owned[p] = d
		keeps[path.Dir(p)]++
		if d.multi != 0 {
			folderOf[p] = true
		}
		for up := path.Dir(p); up != "/" && up != "." && !above[up]; up = path.Dir(up) {
			above[up] = true
		}
	}
	// a folder looked in that is a download's own, or inside one, holds only that download's files
	inside := func(folder string) bool {
		for at := folder; at != "/" && at != "."; at = path.Dir(at) {
			if folderOf[at] {
				return true
			}
		}

		return false
	}

	here := map[string]bool{}
	for _, e := range entries {
		here[e.path] = true
		f.checked++
		_, isData := owned[e.path]
		// rTorrent keeps <HASH>.meta for a download that began as a magnet link after its torrent has come, and removes it with the download
		if hash, isMeta := strings.CutSuffix(path.Base(e.path), ".meta"); isMeta && held[strings.ToUpper(hash)] {
			continue
		}
		if isData || above[e.path] || slices.Contains(look, e.path) || session != "" && within(path.Clean(session), e.path) || inside(path.Dir(e.path)) {
			continue
		}
		at := slices.IndexFunc(found.looked, func(l lookedIn) bool { return l.Folder == path.Dir(e.path) })
		if at < 0 {
			continue
		}
		found.unowned = append(found.unowned, unowned{onDisk: e, in: found.looked[at]})
	}

	paths := make([]string, len(found.unowned))
	for i, u := range found.unowned {
		paths[i] = u.path
	}
	measured, unmeasured := r.sizes(ctx, paths)
	for i := range found.unowned {
		u := &found.unowned[i]
		u.bytes, u.measured = measured[u.path]
		holds := "its size was not measured in time"
		if unmeasured != nil {
			holds = "its size could not be measured, as " + unmeasured.Error()
		}
		if u.measured {
			holds = "it holds " + sized(u.bytes) + " on disk"
		}
		found.bytes[u.in.Holds] += u.bytes

		if u.in.Holds == finished {
			f.add(notice, "no_download_finished", "", u.path, "the %s %s is in %s, where finished downloads are moved to, and no download rTorrent holds keeps its data there: %s. A download removed with its data kept leaves this, as one waiting to be copied elsewhere, so it may be meant; orphan_remove takes it away only when finished is given", u.kind, u.path, u.in.Folder, holds)
		} else {
			f.add(notice, "no_download", "", u.path, "the %s %s is in %s, where downloads are fetched to, and no download rTorrent holds keeps its data there: %s. It is most likely what a download removed part way left behind, and another program's files there would look the same, so look before orphan_remove takes it away", u.kind, u.path, u.in.Folder, holds)
		}
		f.all[len(f.all)-1].Bytes = u.bytes
	}

	// a download with data fetched whose data is not in a folder that was looked in
	for p, d := range owned {
		if d.meta != 0 || d.done == 0 || d.hashing != 0 || here[p] || !slices.Contains(look, path.Dir(p)) || slices.Contains(missing, path.Dir(p)) {
			continue
		}
		f.add(critical, "data_missing", d.hash, d.name, "rTorrent holds %d%% of %s as fetched, and nothing is at %s, where it keeps it: the data was moved or removed. download_check finds what is left; download_move with move_data false tells rTorrent where it went, and download_remove takes the download away", percent(d.done, d.size), d.name, p)
	}

	// where else downloads keep their data, so that a folder not looked in is not taken for one with nothing in it
	for folder, n := range keeps {
		if !slices.Contains(look, folder) {
			found.elsewhere = append(found.elsewhere, keptIn{Folder: folder, Downloads: n})
		}
	}
	slices.SortFunc(found.elsewhere, func(a, b keptIn) int {
		return cmp.Or(cmp.Compare(b.Downloads, a.Downloads), cmp.Compare(a.Folder, b.Folder))
	})
	if len(found.elsewhere) > keptElsewhereAtMost {
		found.elsewhere = found.elsewhere[:keptElsewhereAtMost]
	}

	return found, nil
}

func registerOrphanTools(r *registry) {
	type orphanRemoveIn struct {
		Paths           []string `json:"paths"                      jsonschema:"what to delete, each by its whole path as audit_orphans names it: one or many"`
		Folders         []string `json:"folders,omitempty"          jsonschema:"the folders audit_orphans was given, when it was given any"`
		FinishedFolders []string `json:"finished_folders,omitempty" jsonschema:"the finished_folders audit_orphans was given, when it was given any"`
		Finished        bool     `json:"finished,omitempty"         jsonschema:"delete what is in a folder finished downloads are moved to as well; without it such a path is refused, as it may be waiting to be copied elsewhere"`
		Confirm         bool     `json:"confirm,omitempty"          jsonschema:"delete them: without this nothing is deleted, and the answer says what would go"`
	}
	type orphanRemoveOut struct {
		removal
		Bytes    int64    `json:"size_bytes"               jsonschema:"how much what goes holds on disk together, as far as it was measured"`
		Deleting []string `json:"still_deleting,omitempty" jsonschema:"what was still being deleted when the answer was given: rTorrent's machine goes on by itself, and audit_orphans says when it is gone"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "orphan_remove",
		Description: "Delete files and folders that no download owns from rTorrent's machine, which cannot be undone: only what audit_orphans finds, by the paths it names, and nothing a download keeps. What is where finished downloads are moved to is refused unless finished is given, as it may be waiting to be copied elsewhere. Without confirm nothing is deleted, and the answer says what would go. A large folder takes longer to delete than the answer waits: still_deleting names what rTorrent's machine is still at, and it goes on by itself. It needs rTorrent to trust this caller, as it runs rm.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in orphanRemoveIn) (*mcp.CallToolResult, orphanRemoveOut, error) {
		out := orphanRemoveOut{}
		paths, err := foldersGiven(in.Paths)
		if err != nil || len(paths) == 0 {
			return nil, out, errors.Join(errors.New("no path to delete was named: paths takes each by its whole path, as audit_orphans names it"), err)
		}
		found, err := r.orphanAudit(ctx, in.Folders, in.FinishedFolders)
		if err != nil {
			return nil, out, err
		}

		for _, p := range paths {
			at := slices.IndexFunc(found.unowned, func(u unowned) bool { return u.path == p })
			if at < 0 || strings.Count(p, "/") < 2 {
				return nil, orphanRemoveOut{}, fmt.Errorf("%s is not deleted: audit_orphans does not find it as data no download owns. Only what it names is deleted, and it looks in the folders it is given, so give the same here", p)
			}
			u := found.unowned[at]
			if u.in.Holds == finished && !in.Finished {
				return nil, orphanRemoveOut{}, fmt.Errorf("%s is not deleted: it is in %s, where finished downloads are moved to, so it may be waiting to be copied elsewhere. Give finished to delete it all the same", p, u.in.Folder)
			}

			holds := "size not measured"
			if u.measured {
				holds = sized(u.bytes)
			}
			out.goes("the %s %s, %s, deleted from rTorrent's machine", u.kind, p, holds)
			out.Bytes += u.bytes
		}
		if !in.Confirm {
			out.Note = "nothing was deleted: call again with confirm to delete it, which cannot be undone"

			return nil, out, nil
		}

		// a delete is waited for a while and then left to finish by itself, so that the rest are still begun
		until, begun := time.Now().Add(deletingTime), 0
		var failed []string
		for some := range slices.Chunk(paths, atOnce) {
			wait := max(1, int(time.Until(until).Seconds()))
			said, err := r.capture(ctx, deleteScript, append([]string{strconv.Itoa(wait)}, some...)...)
			if err != nil {
				return nil, orphanRemoveOut{}, fmt.Errorf("rTorrent did not say how deleting %d of the %d paths went, after %d before them: %w. A delete it began may still be going on its machine, so audit_orphans says what is left", len(some), len(paths), begun, err)
			}
			begun += len(some)

			running := false
			var left []string
			for line := range strings.Lines(said) {
				what, p, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
				switch what {
				case "running":
					running = true
				case "left":
					left = append(left, p)
				}
			}
			if running {
				out.Deleting = append(out.Deleting, left...)
			} else {
				failed = append(failed, left...)
			}
		}
		if len(failed) > 0 {
			return nil, orphanRemoveOut{}, fmt.Errorf("%d of %d were not deleted, and are still there: %s. rTorrent's user may not be let to delete them", len(failed), len(paths), strings.Join(failed, ", "))
		}
		out.done()
		if len(out.Deleting) > 0 {
			out.Note = fmt.Sprintf("%d of %d were still being deleted when this answered: rTorrent's machine goes on by itself, and audit_orphans says when they are gone", len(out.Deleting), len(paths))
		}

		return nil, out, nil
	})
}
