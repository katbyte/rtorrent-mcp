package testenv

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strings"
)

// Trackers the test rTorrent can announce to: one that names the seeder as every torrent's peer, one nobody answers, as a tracker that is down,
// and one that knows no torrent, as a private tracker answers for one removed there.
const (
	Tracker      = "http://127.0.0.1:8000/announce"
	TrackerDown  = "http://127.0.0.1:1/announce"
	Unregistered = "http://127.0.0.1:8000/unregistered"
)

// Made is the folder under the data folder a test's own torrents are made in, so that none is mistaken for a made-up download.
const Made = "made"

// TorrentOf is a torrent for a test to make: random bytes, announced to Tracker unless it says otherwise.
type TorrentOf struct {
	// Name is the file it is, or the folder with Files
	Name string
	// Size is how many bytes of random data it holds, in each file
	Size int
	// Files makes it a folder of this many files
	Files int
	// Tracker is where it announces
	Tracker string
	// Private makes it private
	Private bool
	// Missing makes it with no data on disk, as one still to download
	Missing bool
}

// Torrent is a torrent a test made: where its .torrent and data are on rTorrent's machine, the address nginx serves the .torrent at, and the
// .torrent itself.
type Torrent struct {
	File string
	Data string
	URL  string
	Raw  []byte
}

// MakeTorrent makes a torrent of a test's own in the container, so a test can change and remove it without touching what other tests read.
func (e *Env) MakeTorrent(ctx context.Context, of TorrentOf) (*Torrent, error) {
	if of.Name == "" || strings.ContainsAny(of.Name, "/ '\"$`\\") {
		return nil, fmt.Errorf("%q is not a plain name for a torrent", of.Name)
	}
	if of.Tracker == "" {
		of.Tracker = Tracker
	}

	t := &Torrent{File: path.Join(e.Torrents, Made, of.Name+".torrent"), Data: path.Join(e.Data, Made, of.Name), URL: "http://127.0.0.1:8000/fixtures/" + Made + "/" + of.Name + ".torrent"}
	var script strings.Builder
	fmt.Fprintf(&script, "set -eu; mkdir -p %s %s; rm -rf %s %s", path.Dir(t.File), path.Dir(t.Data), t.Data, t.File)
	if of.Files > 0 {
		script.WriteString("; mkdir " + t.Data)
		for i := range of.Files {
			fmt.Fprintf(&script, "; head -c %d /dev/urandom > %s/%d.bin", of.Size, t.Data, i)
		}
	} else {
		fmt.Fprintf(&script, "; head -c %d /dev/urandom > %s", of.Size, t.Data)
	}
	private := ""
	if of.Private {
		private = "-p "
	}
	fmt.Fprintf(&script, "; mktorrent -l 15 %s-a %s -o %s %s > /tmp/mktorrent.log 2>&1 || { cat /tmp/mktorrent.log; exit 1; }", private, of.Tracker, t.File, t.Data)
	if of.Missing {
		script.WriteString("; rm -rf " + t.Data)
	}
	script.WriteString("; base64 -w0 " + t.File)

	out, err := e.Exec(ctx, "sh", "-c", script.String())
	if err != nil {
		return nil, fmt.Errorf("making the torrent %s: %w", of.Name, err)
	}
	if t.Raw, err = base64.StdEncoding.DecodeString(strings.TrimSpace(out)); err != nil {
		return nil, fmt.Errorf("reading the torrent %s back: %w", of.Name, err)
	}

	return t, nil
}

// Huge is a .torrent of one file of any size whose data is nowhere, for a test of a download too large for the disk: no data is made for it, so it
// can be larger than the disk. Its pieces are 128 MB, the largest rTorrent takes, and its tracker is down.
func Huge(name string, size int64) []byte {
	const piece = 128 << 20
	pieces := strings.Repeat("\x07", int((size+piece-1)/piece)*20)

	return fmt.Appendf(nil, "d8:announce%d:%s4:infod6:lengthi%de4:name%d:%s12:piece lengthi%de6:pieces%d:%see", len(TrackerDown), TrackerDown, size, len(name), name, piece, len(pieces), pieces)
}
