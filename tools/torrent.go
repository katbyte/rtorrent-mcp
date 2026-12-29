package tools

import (
	"crypto/sha1" //nolint:gosec // G505: a torrent's info hash is SHA-1 by its own definition, not a choice made here
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// What download_add works out of a torrent before rTorrent is given it: its hash, so the answer can name the download and a second add of one
// rTorrent holds is refused.

// errNotTorrent is data that is not a .torrent file.
var errNotTorrent = errors.New("it is not a .torrent file: one is a bencoded dictionary holding the torrent's info")

// infoHash is a torrent's info hash, as rTorrent writes it: the SHA-1 of its info dictionary exactly as the file holds it.
func infoHash(data []byte) (string, error) {
	if len(data) == 0 || data[0] != 'd' {
		return "", errNotTorrent
	}

	for at := 1; at < len(data) && data[at] != 'e'; {
		key, next, err := bencodedString(data, at)
		if err != nil {
			return "", errNotTorrent
		}
		end, err := bencodedEnd(data, next, 0)
		if err != nil {
			return "", errNotTorrent
		}
		if key == "info" {
			sum := sha1.Sum(data[next:end]) //nolint:gosec // G401: see the import

			return strings.ToUpper(hex.EncodeToString(sum[:])), nil
		}
		at = end
	}

	return "", errNotTorrent
}

// bencodedString is the string that starts at data[at], and where what follows it starts.
func bencodedString(data []byte, at int) (s string, next int, err error) {
	colon := at
	for colon < len(data) && data[colon] >= '0' && data[colon] <= '9' {
		colon++
	}
	if colon == at || colon >= len(data) || data[colon] != ':' {
		return "", 0, errNotTorrent
	}

	n := 0
	for _, c := range data[at:colon] {
		n = n*10 + int(c-'0')
		if n > len(data) {
			return "", 0, errNotTorrent
		}
	}
	end := colon + 1 + n
	if end > len(data) {
		return "", 0, errNotTorrent
	}

	return string(data[colon+1 : end]), end, nil
}

// bencodedEnd is where the value that starts at data[at] ends. A torrent nests a handful deep; one nested past 64 is no torrent.
func bencodedEnd(data []byte, at, depth int) (int, error) {
	if at >= len(data) || depth > 64 {
		return 0, errNotTorrent
	}

	switch data[at] {
	case 'i':
		end := at + 1
		for end < len(data) && data[end] != 'e' {
			end++
		}
		if end >= len(data) {
			return 0, errNotTorrent
		}

		return end + 1, nil
	case 'l', 'd':
		next := at + 1
		for next < len(data) && data[next] != 'e' {
			end, err := bencodedEnd(data, next, depth+1)
			if err != nil {
				return 0, err
			}
			next = end
		}
		if next >= len(data) {
			return 0, errNotTorrent
		}

		return next + 1, nil
	}

	_, end, err := bencodedString(data, at)

	return end, err
}

// magnetHash is the info hash a magnet link names, as rTorrent writes it.
func magnetHash(link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "magnet" {
		return "", fmt.Errorf("%q is not a magnet link", link)
	}

	for _, xt := range u.Query()["xt"] {
		id, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		switch len(id) {
		case 40:
			if _, err := hex.DecodeString(id); err == nil {
				return strings.ToUpper(id), nil
			}
		case 32:
			if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(id)); err == nil {
				return strings.ToUpper(hex.EncodeToString(raw)), nil
			}
		}
	}

	return "", errors.New("the magnet link names no torrent rTorrent can fetch: it needs xt=urn:btih: and the torrent's hash")
}
