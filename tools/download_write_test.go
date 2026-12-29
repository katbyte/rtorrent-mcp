package tools

import (
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// reads are the commands that change nothing, which changes leaves out.
var reads = func() map[string]bool {
	out := map[string]bool{"d.multicall2": true, "f.multicall": true, "t.multicall": true, "p.multicall": true}
	for _, op := range rtorrent.Operations {
		out[op.Method] = out[op.Method] || op.Read
	}

	return out
}()

// changes are the commands the stand-in was sent from the from'th on that change something, each as its name and what it was given.
func changes(rt *rtorrenttest.Server, from int) []string {
	var out []string
	for _, c := range rt.Calls()[from:] {
		if reads[c.Method] {
			continue
		}
		// what is run with sh is said as sh and what it is given, which is what a test checks of it
		said, params := []string{c.Method}, c.Params
		if c.Method == "execute.capture_nothrow" {
			said, params = []string{"sh"}, c.Params[min(5, len(c.Params)):]
		}
		for _, p := range params {
			if _, isTorrent := p.([]byte); isTorrent {
				p = "<torrent>"
			}
			said = append(said, fmt.Sprint(p))
		}
		out = append(out, strings.Join(said, " "))
	}

	return out
}

// sends calls a tool and says the changes it sent, and what it answered.
func sends(t *testing.T, rt *rtorrenttest.Server, s *acctest.Suite, tool string, args map[string]any) (sent []string, got map[string]any) {
	t.Helper()

	from := len(rt.Calls())
	got = s.Call(t, tool, args)

	return changes(rt, from), got
}

// Each tool that starts, stops, pauses, goes on with or checks downloads sends only what each one needs, and says why it left the rest.
func TestEachStepIsTakenOnlyWhereADownloadNeedsIt(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	const hashD, hashE = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	rt.Add(made(hashA, "seeding", nil))
	rt.Add(made(hashB, "paused", map[string]any{"d.is_active": 0}))
	rt.Add(made(hashC, "stopped", map[string]any{"d.state": 0, "d.is_active": 0}))
	rt.Add(made(hashD, "closed", map[string]any{"d.state": 0, "d.is_active": 0, "d.is_open": 0}))
	rt.Add(made(hashE, "checking", map[string]any{"d.hashing": 1}))

	for _, c := range []struct {
		tool       string
		hashes     []string
		want, note string
	}{
		{"download_start", []string{hashA, hashB, hashC}, "d.resume " + hashB + "; d.start " + hashC, "seeding (" + hashA + ") is seeding already"},
		{"download_stop", []string{hashA, hashB, hashC, hashD}, strings.Join([]string{"d.stop " + hashA, "d.close " + hashA, "d.stop " + hashB, "d.close " + hashB, "d.close " + hashC}, "; "), "closed (" + hashD + ") is stopped already"},
		{"download_pause", []string{hashA, hashB, hashC}, "d.pause " + hashA, "paused (" + hashB + ") is paused already; stopped (" + hashC + ") is stopped: download_start starts it"},
		{"download_resume", []string{hashB, hashC, hashA}, "d.resume " + hashB + "; d.start " + hashC, "seeding (" + hashA + ") is seeding already"},
		{"download_check", []string{hashA, hashE}, "d.check_hash " + hashA, "checking (" + hashE + ") is being checked already"},
		{"tracker_announce", []string{hashA, hashC}, "d.tracker_announce " + hashA, "rTorrent asks trackers only for a started download"},
	} {
		sent, got := sends(t, rt, s, c.tool, map[string]any{"hashes": c.hashes})
		if strings.Join(sent, "; ") != c.want || !strings.Contains(acctest.Str(got["note"]), c.note) {
			t.Errorf("%s sent %v and answered %v, want %s and a note of %q", c.tool, sent, got, c.want, c.note)
		}
	}

	sent, got := sends(t, rt, s, "download_start", map[string]any{"hashes": []string{strings.ToLower(hashC), hashC}, "dry_run": true})
	if changed := acctest.Strs(t, got["changes"], "changes"); len(sent) > 0 || !acctest.IsBool(got["dry_run"], true) || strings.Join(changed, "; ") != "would start stopped ("+hashC+")" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
	if _, got := sends(t, rt, s, "download_start", map[string]any{"hashes": []string{hashA}}); len(acctest.Strs(t, got["changes"], "changes")) != 0 {
		t.Errorf("starting what is going answered %v, want no changes", got)
	}
}

// Downloads are named by their hashes, every one of which rTorrent must hold before anything is done to any of them.
func TestAChangeToDownloadsRTorrentDoesNotHoldIsRefusedWhole(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", map[string]any{"d.state": 0}))

	for args, want := range map[string]map[string]any{
		"no download was named":          {"hashes": []string{}},
		`"XYZ" is not a download's hash`: {"hashes": []string{"xyz"}},
		"rTorrent holds no download " + hashB + ", " + hashC + ", so nothing was done": {"hashes": []string{hashA, hashB, hashC}},
	} {
		from := len(rt.Calls())
		if msg := s.CallErr(t, "download_start", want); !strings.Contains(msg, args) || len(changes(rt, from)) > 0 {
			t.Errorf("download_start %v = %q and sent %v, want %q and nothing sent", want, msg, changes(rt, from), args)
		}
	}

	rt2, s2 := standIn(t)
	rt2.Add(made(hashA, "alpha", map[string]any{"d.state": 0}))
	rt2.Refuse("d.start", &rtorrenttest.Fault{Code: -500, Message: "Could not open file"})
	if msg := s2.CallErr(t, "download_start", map[string]any{"hashes": []string{hashA}}); !strings.Contains(msg, "alpha ("+hashA+"): d.start: Could not open file") {
		t.Errorf("a start rTorrent refused = %q", msg)
	}
	rt2.Refuse("d.left_bytes", &rtorrenttest.Fault{Code: -500, Message: "something else"})
	if msg := s2.CallErr(t, "download_start", map[string]any{"hashes": []string{hashA}}); !strings.Contains(msg, "something else") {
		t.Errorf("a download that could not be read = %q", msg)
	}
}

// addStandIn is a stand-in that takes a torrent as rTorrent does: what load and load.raw are sent becomes a download, marked as it was told to mark
// it, until the test says to load nothing.
func addStandIn(t *testing.T, opts Options) (*rtorrenttest.Server, *acctest.Suite, func(hash string)) {
	t.Helper()

	rt := rtorrenttest.New(t)
	rt.Answer("view.list", []string{"main", "seeding", "films"})
	rt.Answer("view.set_visible", 0)
	next := ""
	loads := func(params []any) (any, error) {
		if next == "" {
			return 0, nil
		}
		mark := fmt.Sprint(params[2])
		token := mark[strings.LastIndex(mark, ",")+1:]
		rt.Add(made(next, "added.iso", map[string]any{"d.state": 0, "d.custom=" + addedKey: token}))

		return 0, nil
	}
	rt.Handle("load.verbose", loads)
	rt.Handle("load.raw_verbose", loads)
	opts.EnableWrite, opts.EnableDelete = true, true

	return rt, session(t, rt.URL(), opts), func(hash string) { next = hash }
}

// A torrent is added from each place it can come from, and the answer gives its hash, found by what rTorrent was told to mark it with when the hash
// could not be known first. It is set up as asked before it is started.
func TestDownloadAddAddsATorrentFromWhereverItIs(t *testing.T) {
	t.Parallel()

	data, hash := torrentOf("added.iso", 1<<20)
	local := filepath.Join(t.TempDir(), "added.torrent")
	if err := os.WriteFile(local, data, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args       map[string]any
		hash, load string
	}{
		{map[string]any{"data": base64.StdEncoding.EncodeToString(data)}, hash, "load.raw_verbose  <torrent>"},
		{map[string]any{"local_file": local}, hash, "load.raw_verbose  <torrent>"},
		{map[string]any{"url": "magnet:?xt=urn:btih:" + strings.ToLower(hashA)}, hashA, "load.verbose  magnet:?xt=urn:btih:" + strings.ToLower(hashA)},
		{map[string]any{"url": "https://example.net/added.torrent"}, hashB, "load.verbose  https://example.net/added.torrent"},
		{map[string]any{"path": "/fixtures/added.torrent"}, hashC, "load.verbose  /fixtures/added.torrent"},
	} {
		rt, s, loads := addStandIn(t, Options{})
		loads(c.hash)
		args := map[string]any{"directory": "/data/films", "label": "films", "priority": "high", "views": []string{"films"}}
		maps.Copy(args, c.args)

		sent, got := sends(t, rt, s, "download_add", args)
		if len(sent) != 8 || !strings.HasPrefix(sent[0], c.load+" d.custom.set="+addedKey+",") || got["hash"] != c.hash || got["name"] != "added.iso" {
			t.Errorf("download_add %v sent %v and answered %v", c.args, sent, got)

			continue
		}
		want := []string{"d.directory.set " + c.hash + " /data/films", "d.custom1.set " + c.hash + " films", "d.priority.set " + c.hash + " 3", "d.custom.set " + c.hash + " " + addedKey + " ", "d.views.push_back_unique " + c.hash + " films", "view.set_visible " + c.hash + " films", "d.start " + c.hash}
		if !slices.Equal(sent[1:], want) {
			t.Errorf("download_add %v set it up with %v, want %v", c.args, sent[1:], want)
		}
		if said := strings.Join(acctest.Strs(t, got["changes"], "changes"), "; "); !strings.HasPrefix(said, "added a download from ") || !strings.HasSuffix(said, "put its data in /data/films; labelled it films; gave it the priority high; put it in the view films; started it") {
			t.Errorf("download_add %v said %s", c.args, said)
		}
	}

	rt, s, loads := addStandIn(t, Options{})
	loads(hash)
	sent, got := sends(t, rt, s, "download_add", map[string]any{"data": base64.StdEncoding.EncodeToString(data), "start": false})
	if len(sent) != 2 || sent[1] != "d.custom.set "+hash+" "+addedKey+" " {
		t.Errorf("an add not started sent %v and answered %v", sent, got)
	}
	sent, got = sends(t, rt, s, "download_add", map[string]any{"url": "https://example.net/added.torrent", "dry_run": true})
	if len(sent) != 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "; ") != "would add a download from https://example.net/added.torrent; would start it" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
}

// What download_add is given is checked before rTorrent is: one place the torrent comes from, a priority, a whole folder, views rTorrent has, and a
// torrent it does not hold already. What rTorrent refuses, and a torrent it never shows, is said as such.
func TestDownloadAddRefusesWhatCannotBeAdded(t *testing.T) {
	t.Parallel()

	data, hash := torrentOf("added.iso", 1<<20)
	encoded := base64.StdEncoding.EncodeToString(data)
	dir := t.TempDir()
	large := filepath.Join(dir, "large.torrent")
	if err := os.WriteFile(large, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(large, maxTorrent+1); err != nil {
		t.Fatal(err)
	}

	rt, s, _ := addStandIn(t, Options{addWait: 50 * time.Millisecond})
	rt.Add(made(hashA, "held.iso", map[string]any{"d.custom=" + addedKey: ""}))
	for want, args := range map[string]map[string]any{
		"give one of url, path, data and local_file":                                 {},
		"give one of url, path, data and local_file: where":                          {"url": "https://example.net/a.torrent", "data": encoded},
		`"urgent" is no priority`:                                                    {"data": encoded, "priority": "urgent"},
		`the folder "films" is not a whole path`:                                     {"data": encoded, "directory": "films"},
		`rTorrent has no view "nope"`:                                                {"data": encoded, "views": []string{"nope"}},
		"data is not base64":                                                         {"data": "!!"},
		"the torrent given: it is not a .torrent file":                               {"data": base64.StdEncoding.EncodeToString([]byte("hello"))},
		"cannot be read":                                                             {"local_file": filepath.Join(dir, "missing.torrent")},
		"is 16.0 MiB, too large to be a .torrent file":                               {"local_file": large},
		`"ftp://example.net/a.torrent" is not a web address`:                         {"url": "ftp://example.net/a.torrent"},
		"the magnet link names no torrent":                                           {"url": "magnet:?dn=alpha"},
		`the file "a.torrent" is not a whole path`:                                   {"path": "a.torrent"},
		"rTorrent holds this torrent already, as held.iso":                           {"url": "magnet:?xt=urn:btih:" + hashA},
		"no download came of it in 50ms":                                             {"data": encoded},
		"https://example.net/a.torrent: rTorrent took it and no download came of it": {"url": "https://example.net/a.torrent"},
	} {
		if msg := s.CallErr(t, "download_add", args); !strings.Contains(msg, want) {
			t.Errorf("download_add %v = %q, want %q", args, msg, want)
		}
		if strings.Contains(want, "came of it") {
			continue
		}
		if sent := changes(rt, len(rt.Calls())); len(sent) > 0 {
			t.Errorf("download_add %v sent %v, want nothing", args, sent)
		}
	}

	rt, s, loads := addStandIn(t, Options{})
	loads(hash)
	rt.Refuse("d.directory.set", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "download_add", map[string]any{"data": encoded, "directory": "/data/x"}); !strings.Contains(msg, "the download "+hash+" was added, and was not set up as asked: d.directory.set: no") {
		t.Errorf("a step refused = %q", msg)
	}
	rt.Refuse("load.verbose", &rtorrenttest.Fault{Code: -500, Message: "Could not fetch"})
	if msg := s.CallErr(t, "download_add", map[string]any{"url": "https://example.net/b.torrent"}); !strings.Contains(msg, "rTorrent did not take https://example.net/b.torrent: load.verbose: Could not fetch") {
		t.Errorf("a load refused = %q", msg)
	}
	rt.Refuse("d.name", &rtorrenttest.Fault{Code: -500, Message: "something else"})
	if msg := s.CallErr(t, "download_add", map[string]any{"url": "magnet:?xt=urn:btih:" + hashB}); !strings.Contains(msg, "something else") {
		t.Errorf("a hash that could not be looked up = %q", msg)
	}
	rt.Refuse("d.multicall2", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	rt.Handle("load.verbose", func([]any) (any, error) { return 0, nil })
	if msg := s.CallErr(t, "download_add", map[string]any{"url": "https://example.net/b.torrent"}); !strings.Contains(msg, "busy") {
		t.Errorf("a list that could not be read = %q", msg)
	}
}

// What download_edit is given changes only what is not so already, on each download; a throttle is changed on an active download by stopping it for
// the moment it takes, as rTorrent needs.
func TestDownloadEditChangesOnlyWhatDiffers(t *testing.T) {
	t.Parallel()

	const hashD = "1111111111111111111111111111111111111111"
	rt, s := standIn(t)
	rt.Answer("view.list", []string{"main", "seeding", "films"})
	rt.Answer("view.set_visible", 0)
	rt.Answer("view.set_not_visible", 0)
	rt.Handle("throttle.down.max", func(params []any) (any, error) { return map[bool]int{true: 1024, false: -1}[params[1] == "slow"], nil })
	rt.Answer("throttle.up.max", -1)
	rt.Add(made(hashA, "active", nil))
	rt.Add(made(hashB, "paused", map[string]any{"d.is_active": 0, "d.custom1": "films", "d.priority": 3, "d.views": []string{"main", "films"}}))

	args := map[string]any{"hashes": []string{hashA, hashB}, "label": "films", "priority": "high", "throttle": "slow", "add_views": []string{"films"}, "remove_views": []string{"seeding"}, "custom": map[string]string{"seen": "yes", "new": "1"}}
	sent, got := sends(t, rt, s, "download_edit", map[string]any{"hashes": args["hashes"], "label": "films", "dry_run": true})
	if len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "; ") != `would label active (`+hashA+`) "films"` {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}

	sent, got = sends(t, rt, s, "download_edit", args)
	want := []string{
		"d.custom1.set " + hashA + " films", "d.priority.set " + hashA + " 3", "d.views.push_back_unique " + hashA + " films", "view.set_visible " + hashA + " films",
		"d.views.remove " + hashA + " seeding", "view.set_not_visible " + hashA + " seeding", "d.custom.set " + hashA + " new 1",
		"d.stop " + hashA, "d.throttle_name.set " + hashA + " slow", "d.start " + hashA,
		"d.custom.set " + hashB + " new 1", "d.throttle_name.set " + hashB + " slow",
	}
	if !slices.Equal(sent, want) || len(acctest.Strs(t, got["changes"], "changes")) != 8 {
		t.Errorf("download_edit sent\n%s\nand answered %v, want\n%s", strings.Join(sent, "\n"), got, strings.Join(want, "\n"))
	}
	rt.Add(made(hashC, "done", map[string]any{"d.custom1": "films", "d.priority": 3, "d.throttle_name": "slow", "d.views": []string{"main", "films"}, "d.custom.items": map[string]any{"seen": "yes", "new": "1"}}))
	args["hashes"] = []string{hashC}
	if sent, got := sends(t, rt, s, "download_edit", args); len(sent) > 0 || len(acctest.Strs(t, got["changes"], "changes")) != 0 {
		t.Errorf("an edit of a download as asked already sent %v and answered %v, want nothing", sent, got)
	}

	for want, args := range map[string]map[string]any{
		`"urgent" is no priority`:               {"hashes": []string{hashA}, "priority": "urgent"},
		`rTorrent has no view "nope"`:           {"hashes": []string{hashA}, "remove_views": []string{"nope"}},
		`rTorrent has no throttle named "fast"`: {"hashes": []string{hashA}, "throttle": "fast"},
		"rTorrent holds no download " + hashD:   {"hashes": []string{hashD}, "label": "x"},
	} {
		if msg := s.CallErr(t, "download_edit", args); !strings.Contains(msg, want) {
			t.Errorf("download_edit %v = %q, want %q", args, msg, want)
		}
	}
	rt.Refuse("d.custom1.set", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "download_edit", map[string]any{"hashes": []string{hashA}, "label": "other"}); !strings.Contains(msg, "active ("+hashA+"): d.custom1.set: no") {
		t.Errorf("a change refused = %q", msg)
	}
	rt.Refuse("d.views", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "download_edit", map[string]any{"hashes": []string{hashA}, "label": "other"}); !strings.Contains(msg, "unread") {
		t.Errorf("a download that could not be read = %q", msg)
	}
	rt.Refuse("throttle.up.max", &rtorrenttest.Fault{Code: -500, Message: "unasked"})
	if msg := s.CallErr(t, "download_edit", map[string]any{"hashes": []string{hashA}, "throttle": "slow"}); !strings.Contains(msg, "unasked") {
		t.Errorf("a throttle that could not be read = %q", msg)
	}
	rt.Refuse("view.list", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "download_edit", map[string]any{"hashes": []string{hashA}, "add_views": []string{"films"}}); !strings.Contains(msg, "unlisted") {
		t.Errorf("views that could not be listed = %q", msg)
	}
}

// shellAnswers has the stand-in run what download_move and download_remove give sh by answering each script as answer says, by what it is given.
func shellAnswers(rt *rtorrenttest.Server, answer func(args []string) string) {
	rt.Handle("execute.capture_nothrow", func(params []any) (any, error) {
		args := make([]string, 0, len(params))
		for _, p := range params[5:] {
			args = append(args, fmt.Sprint(p))
		}

		return answer(args), nil
	})
}

// A download is stopped, its data moved and rTorrent told where it is, then put back as it was: started, or paused. One that is there already is
// left, and with move_data false only rTorrent is told.
func TestDownloadMoveMovesTheDataAndPutsTheDownloadBackAsItWas(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	shellAnswers(rt, func([]string) string { return "\nrc=0" })
	rt.Add(made(hashA, "a.bin", map[string]any{"d.directory": "/data/old", "d.is_multi_file": 0}))
	rt.Add(made(hashB, "b", map[string]any{"d.directory": "/data/old/b", "d.is_active": 0}))
	rt.Add(made(hashC, "c.bin", map[string]any{"d.directory": "/data/new/", "d.is_multi_file": 0, "d.state": 0}))

	sent, got := sends(t, rt, s, "download_move", map[string]any{"hashes": []string{hashA, hashB, hashC}, "directory": "/data/new/"})
	want := []string{
		"sh", "d.stop " + hashA, "d.close " + hashA, "sh /data/old/a.bin /data/new", "d.directory.set " + hashA + " /data/new", "d.start " + hashA,
		"sh", "d.stop " + hashB, "d.close " + hashB, "sh /data/old/b /data/new", "d.directory.set " + hashB + " /data/new", "d.start " + hashB, "d.pause " + hashB,
	}
	if !slices.Equal(sent, want) || !strings.Contains(acctest.Str(got["note"]), "c.bin ("+hashC+") is in /data/new already") {
		t.Errorf("download_move sent\n%s\nand answered %v, want\n%s", strings.Join(sent, "\n"), got, strings.Join(want, "\n"))
	}

	sent, _ = sends(t, rt, s, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/else", "move_data": false})
	if strings.Join(sent, "; ") != "d.stop "+hashA+"; d.close "+hashA+"; d.directory.set "+hashA+" /data/else; d.start "+hashA {
		t.Errorf("a move telling rTorrent only sent %v", sent)
	}
	sent, got = sends(t, rt, s, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/other", "dry_run": true})
	if len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would move a.bin ("+hashA+") from /data/else to /data/other" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
}

// A move that cannot be made puts the download back as it was and says why; one rTorrent will not run sh for is refused before anything is stopped.
func TestDownloadMoveThatFailsLeavesTheDownloadAsItWas(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	shellAnswers(rt, func(args []string) string {
		if len(args) == 0 {
			return "\nrc=0"
		}

		return "/data/new has a.bin in it already\nrc=1"
	})
	rt.Add(made(hashA, "a.bin", map[string]any{"d.directory": "/data/old", "d.is_multi_file": 0, "d.is_active": 0}))

	from := len(rt.Calls())
	if msg := s.CallErr(t, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/new"}); !strings.Contains(msg, "a.bin ("+hashA+") was not moved, and is as it was: on rTorrent's machine: /data/new has a.bin in it already") {
		t.Errorf("a move that failed = %q", msg)
	}
	if sent := changes(rt, from); len(sent) != 6 || sent[4] != "d.start "+hashA || sent[5] != "d.pause "+hashA {
		t.Errorf("a move that failed sent %v, want the download started and paused again after", sent)
	}

	rt.Refuse("execute.capture_nothrow", rtorrenttest.ErrUntrusted)
	from = len(rt.Calls())
	if msg := s.CallErr(t, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/new"}); !strings.Contains(msg, "rTorrent runs no program for a caller it does not trust") {
		t.Errorf("a move for a caller rTorrent does not trust = %q", msg)
	}
	if sent := changes(rt, from); len(sent) != 1 {
		t.Errorf("a move for a caller rTorrent does not trust sent %v, want only the try", sent)
	}

	for _, refused := range []string{"d.stop", "d.close"} {
		rt2, s2 := standIn(t)
		rt2.Add(made(hashA, "a.bin", map[string]any{"d.directory": "/data/old", "d.is_multi_file": 0}))
		rt2.Refuse(refused, &rtorrenttest.Fault{Code: -500, Message: "no"})
		if msg := s2.CallErr(t, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/new", "move_data": false}); !strings.Contains(msg, "was not moved, and is as it was: "+refused+": no") {
			t.Errorf("a move whose %s was refused = %q", refused, msg)
		}
	}
	for refused, want := range map[string]string{"d.directory.set": "was moved to /data/new, and rTorrent was not told", "d.start": "did not start again", "d.pause": "did not pause again"} {
		rt2, s2 := standIn(t)
		shellAnswers(rt2, func([]string) string { return "\nrc=0" })
		rt2.Add(made(hashA, "a.bin", map[string]any{"d.directory": "/data/old", "d.is_multi_file": 0, "d.is_active": 0}))
		rt2.Refuse(refused, &rtorrenttest.Fault{Code: -500, Message: "no"})
		if msg := s2.CallErr(t, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "/data/new"}); !strings.Contains(msg, want) {
			t.Errorf("a move whose %s was refused = %q, want %q", refused, msg, want)
		}
	}
	if msg := s.CallErr(t, "download_move", map[string]any{"hashes": []string{hashA}, "directory": "new"}); !strings.Contains(msg, `the folder "new" is not a whole path`) {
		t.Errorf("a folder that is not a whole path = %q", msg)
	}
}

// Without confirm a removal says what would go and removes nothing; with it each download goes, and with delete_data its data, never a folder that
// is not a download's own.
func TestDownloadRemoveRemovesOnlyWithConfirm(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	var deleted []string
	shellAnswers(rt, func(args []string) string {
		deleted = append(deleted, args...)

		return "\nrc=0"
	})
	rt.Answer("directory.default", "/data")
	rt.Answer("session.path", "/session/")
	rt.Add(made(hashA, "a.bin", map[string]any{"d.directory": "/data/films", "d.is_multi_file": 0}))
	rt.Add(made(hashB, "b", map[string]any{"d.directory": "/data/films/b"}))

	sent, got := sends(t, rt, s, "download_remove", map[string]any{"hashes": []string{hashA, hashB}})
	if len(sent) > 0 || len(acctest.Strs(t, got["would_go"], "would_go")) != 2 || !acctest.IsBool(got["removed"], false) || !strings.Contains(acctest.Str(got["note"]), "the data is left where it is") {
		t.Errorf("a removal without confirm sent %v and answered %v", sent, got)
	}
	sent, got = sends(t, rt, s, "download_remove", map[string]any{"hashes": []string{hashA, hashB}, "delete_data": true})
	if goes := acctest.Strs(t, got["would_go"], "would_go"); len(sent) > 0 || len(goes) != 4 || goes[1] != "its data at /data/films/a.bin, deleted from rTorrent's machine" {
		t.Errorf("a removal of data without confirm sent %v and answered %v", sent, got)
	}

	sent, got = sends(t, rt, s, "download_remove", map[string]any{"hashes": []string{hashA}, "confirm": true})
	if strings.Join(sent, "; ") != "d.erase "+hashA || !acctest.IsBool(got["removed"], true) || got["would_go"] != nil {
		t.Errorf("a removal sent %v and answered %v", sent, got)
	}
	_, got = sends(t, rt, s, "download_remove", map[string]any{"hashes": []string{hashA, hashB}, "delete_data": true, "confirm": true})
	if strings.Join(deleted, " ") != "/data/films/a.bin /data/films/b" || !acctest.IsBool(got["removed"], true) {
		t.Errorf("a removal of data deleted %v and answered %v", deleted, got)
	}

	for name, over := range map[string]map[string]any{
		"/data":    {"d.directory": "/data/", "d.is_multi_file": 1},
		"/session": {"d.directory": "/session", "d.is_multi_file": 1},
		"/data/x":  {"d.directory": "data", "d.name": "x", "d.is_multi_file": 0},
		"/top":     {"d.directory": "/top", "d.is_multi_file": 1},
	} {
		rt2, s2 := standIn(t)
		rt2.Answer("directory.default", "/data")
		rt2.Answer("session.path", "/session/")
		rt2.Add(made(hashC, "c", over))
		if msg := s2.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashC}, "delete_data": true, "confirm": true}); !strings.Contains(msg, "which is not deleted") {
			t.Errorf("deleting the data of a download kept at %s = %q", name, msg)
		}
	}

	rt.Refuse("execute.capture_nothrow", rtorrenttest.ErrUntrusted)
	from := len(rt.Calls())
	if msg := s.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashB}, "delete_data": true, "confirm": true}); !strings.Contains(msg, "rTorrent runs no program for a caller it does not trust") || len(changes(rt, from)) != 1 {
		t.Errorf("deleting data for a caller rTorrent does not trust = %q, and sent %v", msg, changes(rt, from))
	}
	rt.Refuse("session.path", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashB}, "delete_data": true}); !strings.Contains(msg, "unread") {
		t.Errorf("rTorrent's folders that could not be read = %q", msg)
	}
	rt.Refuse("d.erase", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashB}, "confirm": true}); !strings.Contains(msg, "b ("+hashB+") was not removed: d.erase: no") {
		t.Errorf("a removal refused = %q", msg)
	}
	if msg := s.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashC}, "confirm": true}); !strings.Contains(msg, "rTorrent holds no download") {
		t.Errorf("removing a download rTorrent does not hold = %q", msg)
	}

	rt3, s3 := standIn(t)
	shellAnswers(rt3, func(args []string) string {
		if len(args) == 0 {
			return "\nrc=0"
		}

		return "rm: cannot remove\nrc=1"
	})
	rt3.Answer("directory.default", "/data")
	rt3.Answer("session.path", "/session")
	rt3.Add(made(hashA, "a", nil))
	if msg := s3.CallErr(t, "download_remove", map[string]any{"hashes": []string{hashA}, "delete_data": true, "confirm": true}); !strings.Contains(msg, "a ("+hashA+") was removed, and its data at /data/a was not deleted: on rTorrent's machine: rm: cannot remove") {
		t.Errorf("data that could not be deleted = %q", msg)
	}
}

// rTorrent starts no download whose last check failed, or that it closed as space ran low, so start and resume say so and send nothing.
func TestADownloadHeldByACheckIsNotStarted(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "held", map[string]any{"d.is_active": 0, "d.is_open": 0, "d.hashing_failed": 1}))
	for _, tool := range []string{"download_start", "download_resume"} {
		if sent, got := sends(t, rt, s, tool, map[string]any{"hashes": []string{hashA}}); len(sent) != 0 || !strings.Contains(acctest.Str(got["note"]), "download_check checks it") {
			t.Errorf("%s of a download held by its check sent %v and answered %v", tool, sent, got)
		}
	}
}
