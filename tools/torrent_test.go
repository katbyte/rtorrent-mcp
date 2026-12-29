package tools

import (
	"crypto/sha1" //nolint:gosec // G505: a torrent's info hash is SHA-1 by its own definition
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

// torrentOf is a .torrent file of one file, and its info hash worked out apart from infoHash.
func torrentOf(name string, size int) (data []byte, hash string) {
	info := fmt.Sprintf("d6:lengthi%de4:name%d:%s12:piece lengthi32768e6:pieces20:%se", size, len(name), name, strings.Repeat("x", 20))
	sum := sha1.Sum([]byte(info)) //nolint:gosec // G401: see the import

	return []byte("d8:announce30:http://127.0.0.1:8000/announce7:comment5:hello4:info" + info + "4:listl1:ai3eee"), strings.ToUpper(hex.EncodeToString(sum[:]))
}

// A torrent's hash is the SHA-1 of its info as the file holds it, wherever info falls among the rest, and data that is not a torrent is refused.
func TestATorrentsHashIsTheHashOfItsInfo(t *testing.T) {
	t.Parallel()

	data, want := torrentOf("alpha.bin", 1<<20)
	if got, err := infoHash(data); err != nil || got != want {
		t.Errorf("infoHash = %s, %v, want %s", got, err, want)
	}
	nested := strings.Repeat("l", 70) + strings.Repeat("e", 70)

	for _, bad := range []string{"", "hello", "d4:name5:alphae", "d4:info", "d4:infoi3", "d4:infol1:a", "d4:info5:ab", "dx:info", "d4:info" + nested + "e", "d99999999999:infoe", "di3e4:infoi3ee"} {
		if _, err := infoHash([]byte(bad)); err == nil {
			t.Errorf("infoHash(%q) took it for a torrent", bad)
		}
	}
}

// A magnet link's hash is read as hex or as base32, and a link that names none is refused.
func TestAMagnetLinksHashIsReadAsHexOrBase32(t *testing.T) {
	t.Parallel()

	for link, want := range map[string]string{
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=alpha": "0123456789ABCDEF0123456789ABCDEF01234567",
		"magnet:?xt=urn:sha1:x&xt=urn:btih:AERUKZ4JVPG66AJDIVTYTK6N54ASGRLH":    "0123456789ABCDEF0123456789ABCDEF01234567",
	} {
		if got, err := magnetHash(link); err != nil || got != want {
			t.Errorf("magnetHash(%s) = %s, %v, want %s", link, got, err, want)
		}
	}
	for _, bad := range []string{"http://example.net/a.torrent", "magnet:?dn=alpha", "magnet:?xt=urn:btih:zz23456789abcdef0123456789abcdef01234567", "magnet:?xt=urn:btih:0189", "magnet:?xt=urn:btih:%zz"} {
		if _, err := magnetHash(bad); err == nil {
			t.Errorf("magnetHash(%s) found a hash", bad)
		}
	}
}
