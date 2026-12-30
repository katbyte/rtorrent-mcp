package tools

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A download added by a magnet link has no torrent until a peer gives it one, and until then rTorrent calls it by its hash, <HASH>.meta. The name
// the link carries is in none of rTorrent's commands, only in the file it keeps the link in, in its session folder, so it is read from there.

// magnetLinkScript prints, for each file it is given, the link rTorrent wrote in it with its length before it, or an empty line: one line a file.
const magnetLinkScript = `for f in "$@"; do
	printf '%s\n' "$(LC_ALL=C grep -a -o '10:magnet-uri[0-9]*:magnet:?[ -~]*' "$f" 2>/dev/null | head -n 1)"
done`

// magnetLink is a link as magnetLinkScript prints it: its length, then the link and whatever the file holds after it.
var magnetLink = regexp.MustCompile(`^10:magnet-uri(\d+):(magnet:\?.*)$`)

// magnetName is the name a magnet link carries, from a line magnetLinkScript printed, or "" for a link with none.
func magnetName(line string) string {
	m := magnetLink.FindStringSubmatch(strings.TrimRight(line, "\r"))
	if m == nil {
		return ""
	}
	link := m[2]
	if n, err := strconv.Atoi(m[1]); err == nil && n < len(link) {
		link = link[:n]
	}
	said, err := url.ParseQuery(strings.TrimPrefix(link, "magnet:?"))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(said.Get("dn"))
}

// magnetNames is the name each magnet link carries, by hash, for the downloads whose torrents have not come. A link that carries none, and one that
// could not be read, as for a caller rTorrent does not trust, has none here, and the error says why some were not read. Each link is read once
// and kept.
func (r *registry) magnetNames(ctx context.Context, hashes []string) (map[string]string, error) {
	names := map[string]string{}
	var unread []string
	for _, h := range hashes {
		if name, known := r.magnets.Load(h); known {
			names[h] = text(name)
		} else {
			unread = append(unread, h)
		}
	}
	if len(unread) == 0 {
		return names, nil
	}

	var session string
	if _, err := r.ask(ctx, "", []question{{command: "session.path", into: &session}}); err != nil || session == "" {
		return names, cmp.Or(err, errors.New("rTorrent keeps no session folder"))
	}
	for some := range slices.Chunk(unread, atOnce) {
		files := make([]string, len(some))
		for i, h := range some {
			files[i] = path.Join(session, h+".torrent")
		}
		// a read that fails is tried once more: rTorrent runs one program at a time, and is now and then too busy for one
		out, err := r.capture(ctx, magnetLinkScript, files...)
		if err != nil && !errors.Is(err, errUntrusted) {
			out, err = r.capture(ctx, magnetLinkScript, files...)
		}
		if err != nil {
			return names, err
		}

		lines := strings.Split(out, "\n")
		for i, h := range some {
			name := ""
			if i < len(lines) {
				name = magnetName(lines[i])
			}
			r.magnets.Store(h, name)
			names[h] = name
		}
	}

	return names, nil
}
