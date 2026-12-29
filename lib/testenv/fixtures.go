package testenv

// fixtures.go loads the made-up downloads testrtorrent/furnish.sh makes, and waits until each has settled: checked against its data, its
// tracker heard from, and the one being downloaded talking to its peer.

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
)

// Label is the label every made-up download carries, as ruTorrent keeps one in d.custom1; Custom the custom field each holds its own name
// in; and View the view they are all in.
const (
	Label  = "fixtures"
	Custom = "fixture"
	View   = "fixtures"
)

// Download is one made-up download, as a test finds it.
type Download struct {
	Hash string
	Name string
}

// Downloads are the made-up downloads every suite finds loaded.
type Downloads struct {
	// Seeding is one file, all of it on disk, started: done and seeding
	Seeding Download
	// Private is a folder of three files, private, all of it on disk, started
	Private Download
	// Stuck is one file that is not on disk, started, its tracker down: downloading, with nobody to download from
	Stuck Download
	// Stopped is one file, all of it on disk, loaded and never started
	Stopped Download
	// Leeching is one large file only the seeder has, started: downloading from it, slowly, for hours
	Leeching Download
	// Peer is the seeder, as Leeching's peer: its target, <hash>:p<id>
	Peer string
}

// fixture is one .torrent furnish.sh makes: the download it is, where its data goes under the data folder, and whether it is started.
type fixture struct {
	file, name, dir string
	started         bool
	into            func(d *Downloads) *Download
}

var fixtures = []fixture{
	{"alpha.torrent", "alpha.bin", "seed", true, func(d *Downloads) *Download { return &d.Seeding }},
	{"bravo.torrent", "bravo", "seed", true, func(d *Downloads) *Download { return &d.Private }},
	{"charlie.torrent", "charlie.bin", "seed", true, func(d *Downloads) *Download { return &d.Stuck }},
	{"delta.torrent", "delta.bin", "seed", false, func(d *Downloads) *Download { return &d.Stopped }},
	{"echo.torrent", "echo.bin", "leech", true, func(d *Downloads) *Download { return &d.Leeching }},
}

// Furnish loads every made-up download that is not loaded yet and waits until each has settled, so a test meets each as it will stay.
func (e *Env) Furnish(ctx context.Context, c *rtorrent.Client) (*Downloads, error) {
	if err := e.throwaway(ctx); err != nil {
		return nil, err
	}

	have, err := loaded(ctx, c)
	if err != nil {
		return nil, err
	}

	for _, f := range fixtures {
		if _, ok := have[f.name]; ok {
			continue
		}
		args := []any{path.Join(e.Torrents, f.file), "d.directory.set=" + path.Join(e.Data, f.dir), "d.custom1.set=" + Label, "d.custom.set=" + Custom + "," + f.name, "d.views.push_back_unique=" + View, "view.set_visible=" + View}
		if f.started {
			_, err = c.LoadStartVerbose(ctx, "", args)
		} else {
			_, err = c.LoadVerbose(ctx, "", args)
		}
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", f.file, err)
		}
	}

	deadline := time.Now().Add(2 * time.Minute)
	for {
		out, waiting, err := settled(ctx, c)
		if err != nil {
			return nil, err
		}
		if waiting == "" {
			return out, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the made-up downloads had not settled after two minutes: %s", waiting)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// settled is the made-up downloads, or what is still being waited for.
func settled(ctx context.Context, c *rtorrent.Client) (*Downloads, string, error) {
	have, err := loaded(ctx, c)
	if err != nil {
		return nil, "", err
	}

	out := &Downloads{}
	for _, f := range fixtures {
		got, ok := have[f.name]
		if !ok {
			return nil, f.name + " to be loaded", nil
		}
		*f.into(out) = Download{Hash: got.hash, Name: f.name}
		if !f.started {
			continue
		}
		if got.hashing || !got.checked {
			return nil, f.name + " to be checked against its data", nil
		}

		// a tracker that has answered, or failed to, has numbers of its own to read
		var trackers [][]int64
		r, asked := c.TMulticall(ctx, got.hash, []any{"", "t.success_counter=", "t.failed_counter="})
		if err := read(r.Answer, asked, &trackers); err != nil {
			return nil, "", err
		}
		if len(trackers) == 0 || trackers[0][0]+trackers[0][1] == 0 {
			return nil, f.name + "'s tracker to answer or fail", nil
		}
	}

	var peers [][]string
	r, err := c.PMulticall(ctx, out.Leeching.Hash, []any{"", "p.id="})
	if err := read(r.Answer, err, &peers); err != nil {
		return nil, "", err
	}
	if len(peers) == 0 {
		return nil, "echo.bin to find the seeder", nil
	}
	out.Peer = out.Leeching.Hash + ":p" + peers[0][0]

	// some of it come down, so what it has downloaded and how fast are numbers to read
	if have[out.Leeching.Name].down == 0 {
		return nil, "echo.bin to download from the seeder", nil
	}

	return out, "", nil
}

// read is what a command answered, read into into, or the error it failed with. The answer is as the client types it, which is any until a
// real rTorrent has been heard to answer it (api-defs/rtorrent-answers-*.json), so it goes through JSON either way.
func read(answer any, err error, into any) error {
	if err != nil {
		return err
	}
	data, err := json.Marshal(answer)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, into)
}

// state is how far rTorrent has got with one download.
type state struct {
	hash    string
	hashing bool
	checked bool
	down    int64
}

// loaded is every download rTorrent holds, by name.
func loaded(ctx context.Context, c *rtorrent.Client) (map[string]state, error) {
	var rows [][]any
	got, err := c.DMulticall2(ctx, "", []any{"main", "d.hash=", "d.name=", "d.hashing=", "d.is_hash_checked=", "d.down.total="})
	if err := read(got.Answer, err, &rows); err != nil {
		return nil, fmt.Errorf("listing the downloads: %w", err)
	}

	out := map[string]state{}
	for _, row := range rows {
		if len(row) != 5 {
			return nil, fmt.Errorf("a download is listed as %v, not its hash, name, two states and what it has downloaded", row)
		}
		hash, isHash := row[0].(string)
		name, isName := row[1].(string)
		hashing, isHashing := row[2].(float64)
		checked, isChecked := row[3].(float64)
		down, isDown := row[4].(float64)
		if !isHash || !isName || !isHashing || !isChecked || !isDown {
			return nil, fmt.Errorf("a download is listed as %v, not text for its hash and name and numbers for the rest", row)
		}
		out[name] = state{hash: strings.ToUpper(hash), hashing: hashing != 0, checked: checked != 0, down: int64(down)}
	}

	return out, nil
}
