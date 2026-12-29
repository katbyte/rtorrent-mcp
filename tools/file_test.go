package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// A download's files are listed with how much of each is here and whether it is fetched, narrowed by part of a path and a page at a time.
func TestFileListListsADownloadsFiles(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", nil))

	rows := acctest.Rows(t, s.Call(t, "file_list", map[string]any{"hash": hashA})["files"], "files")
	if len(rows) != 2 || rows[0]["path"] != "disc/one.iso" || rows[0]["percent_done"] != float64(100) || rows[0]["priority"] != "normal" || rows[1]["percent_done"] != float64(50) || rows[1]["priority"] != "off" {
		t.Errorf("file_list = %v", rows)
	}
	if got := s.Call(t, "file_list", map[string]any{"hash": hashA, "path": "readme"}); got["total"] != float64(1) {
		t.Errorf("file_list narrowed to readme = %v", got)
	}
	if msg := s.CallErr(t, "file_list", map[string]any{"hash": hashB}); !strings.Contains(msg, "rTorrent holds no download") {
		t.Errorf("a download rTorrent does not hold = %q", msg)
	}
}

// Files are chosen by place or part of a path, only those not at the priority asked are changed, and rTorrent is then told to take them up.
func TestFileEditSetsWhichFilesAreFetched(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", nil))

	if sent, got := sends(t, rt, s, "file_edit", map[string]any{"hash": hashA, "files": []int{0}, "priority": "normal"}); len(sent) > 0 || len(acctest.Strs(t, got["changes"], "changes")) != 0 {
		t.Errorf("a file at the priority asked sent %v and answered %v", sent, got)
	}
	if sent, got := sends(t, rt, s, "file_edit", map[string]any{"hash": hashA, "files": []int{1}, "priority": "high", "dry_run": true}); len(sent) > 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would set README.txt to high" {
		t.Errorf("a dry run sent %v and answered %v", sent, got)
	}
	if sent, _ := sends(t, rt, s, "file_edit", map[string]any{"hash": strings.ToLower(hashA), "files": []int{1, 1}, "path": "readme", "priority": "high"}); strings.Join(sent, "; ") != "f.priority.set "+hashA+":f1 2; d.update_priorities "+hashA {
		t.Errorf("file_edit by place sent %v", sent)
	}
	if sent, _ := sends(t, rt, s, "file_edit", map[string]any{"hash": hashA, "path": "DISC/", "priority": "off"}); strings.Join(sent, "; ") != "f.priority.set "+hashA+":f0 0; d.update_priorities "+hashA {
		t.Errorf("file_edit by path sent %v", sent)
	}

	for want, args := range map[string]map[string]any{
		`"first" is no file priority`:          {"hash": hashA, "files": []int{0}, "priority": "first"},
		"no file was named":                    {"hash": hashA, "priority": "off"},
		"the download has no file 2: it has 2": {"hash": hashA, "files": []int{2}, "priority": "off"},
		`no file of the download has "nope"`:   {"hash": hashA, "path": "nope", "priority": "off"},
		"rTorrent holds no download " + hashB:  {"hash": hashB, "files": []int{0}, "priority": "off"},
	} {
		if msg := s.CallErr(t, "file_edit", args); !strings.Contains(msg, want) {
			t.Errorf("file_edit %v = %q, want %q", args, msg, want)
		}
	}
	rt.Refuse("d.update_priorities", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "file_edit", map[string]any{"hash": hashA, "files": []int{0}, "priority": "high"}); !strings.Contains(msg, "rTorrent did not take them up") {
		t.Errorf("priorities not taken up = %q", msg)
	}
	rt.Refuse("f.priority.set", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "file_edit", map[string]any{"hash": hashA, "files": []int{0}, "priority": "normal"}); !strings.Contains(msg, "disc/one.iso was not set to normal") {
		t.Errorf("a priority refused = %q", msg)
	}
	rt.Refuse("f.multicall", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "file_list", map[string]any{"hash": hashA}); !strings.Contains(msg, "unlisted") {
		t.Errorf("files that could not be listed = %q", msg)
	}
}

// Every label in use is counted with its downloads' states, size and how much is here, and the downloads with none come last.
func TestLabelListCountsEachLabel(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Add(made(hashA, "alpha", nil))
	rt.Add(made(hashB, "bravo", map[string]any{"d.custom1": "Linux", "d.complete": 0, "d.completed_bytes": 0, "d.down.rate": 10}))
	rt.Add(made(hashC, "charlie", map[string]any{"d.custom1": "", "d.state": 0}))
	rt.Add(made("1111111111111111111111111111111111111111", "delta", map[string]any{"d.custom1": "Linux", "d.completed_bytes": 1 << 19, "d.complete": 0}))

	rows := acctest.Rows(t, s.Call(t, "label_list", nil)["labels"], "labels")
	if len(rows) != 3 || rows[0]["label"] != "Linux" || rows[1]["label"] != "linux" || rows[2]["label"] != "" {
		t.Fatalf("label_list = %v", rows)
	}
	if l := rows[0]; l["downloads"] != float64(2) || l["percent_done"] != float64(25) || l["size_bytes"] != float64(2<<20) || acctest.Object(t, l["by_state"], "by_state")["downloading"] != float64(2) {
		t.Errorf("the label Linux = %v", l)
	}
	if l := rows[2]; l["downloads"] != float64(1) || acctest.Object(t, l["by_state"], "by_state")["stopped"] != float64(1) || l["uploaded_bytes"] != float64(3<<20) {
		t.Errorf("the downloads with no label = %v", l)
	}

	rt.Refuse("d.multicall2", &rtorrenttest.Fault{Code: -500, Message: "unlisted"})
	if msg := s.CallErr(t, "label_list", nil); !strings.Contains(msg, "unlisted") {
		t.Errorf("downloads that could not be listed = %q", msg)
	}
}
