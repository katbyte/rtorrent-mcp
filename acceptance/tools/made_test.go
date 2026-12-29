//go:build acceptance

package tools_test

import (
	"context"
	"encoding/base64"
	"maps"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
)

// madeFolder is where the downloads a test adds for itself keep their data.
var madeFolder = path.Join("/data", testenv.Made)

// added is a download a test makes and adds for itself with download_add, so it can change and remove it without touching the made-up downloads the
// other tests read. args are given to download_add beside the torrent. It is removed with its data when the test ends.
func added(t *testing.T, of testenv.TorrentOf, args map[string]any) (string, *testenv.Torrent) {
	t.Helper()

	tor, err := env.MakeTorrent(t.Context(), of)
	if err != nil {
		t.Fatal(err)
	}
	given := map[string]any{"data": base64.StdEncoding.EncodeToString(tor.Raw), "directory": madeFolder}
	maps.Copy(given, args)
	hash := acctest.Str(suite.Call(t, "download_add", given)["hash"])
	removed(t, hash, tor.Data, tor.File)

	return hash, tor
}

// removed removes a download and what it kept on rTorrent's machine when the test ends, whatever the test did to it.
func removed(t *testing.T, hash string, paths ...string) {
	t.Helper()

	// the test's own context has ended by the time its cleanups run
	t.Cleanup(func() {
		ctx := context.Background()
		_ = rpc.Call(ctx, "d.erase", []any{hash}, nil)
		// a test may have taken away rTorrent's own leave to read what it made
		if len(paths) > 0 {
			_, _ = env.Exec(ctx, append([]string{"chmod", "-R", "u+rwX"}, paths...)...)
			_, _ = env.Exec(ctx, append([]string{"rm", "-rf"}, paths...)...)
		}
	})
}

// eventually waits for ok, failing the test when it is not so within half a minute.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(30 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within half a minute", what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// state is the state download_get says a download is in.
func state(t *testing.T, hash string) string {
	t.Helper()

	return acctest.Str(suite.Call(t, "download_get", map[string]any{"hash": hash})["state"])
}

// settles waits for a download to be in a state.
func settles(t *testing.T, hash, want string) {
	t.Helper()

	eventually(t, hash+" "+want, func() bool { return state(t, hash) == want })
}

// exists says whether a path is there on rTorrent's machine.
func exists(t *testing.T, p string) bool {
	t.Helper()

	_, err := env.Exec(t.Context(), "test", "-e", p)

	return err == nil
}

// changes is what a write answered it did.
func changes(t *testing.T, got map[string]any) string {
	t.Helper()

	return strings.Join(acctest.Strs(t, got["changes"], "changes"), "; ")
}
