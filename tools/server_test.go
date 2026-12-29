package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// serverAnswers are what a made-up rTorrent says of itself.
var serverAnswers = map[string]any{
	"system.client_version": "0.16.31", "system.library_version": "0.16.31", "system.api_version": "33", "system.hostname": "seedbox", "system.pid": 4242,
	"system.time": 1797994000, "directory.default": "/data", "session.path": "/session/", "network.listen.port": 50000, "view.size": 3,
	"throttle.global_down.rate": 1024, "throttle.global_up.rate": 512, "throttle.global_down.max_rate": 0, "throttle.global_up.max_rate": 102400,
	"throttle.global_down.total": 1 << 30, "throttle.global_up.total": 1 << 31,
}

// answering is a stand-in that answers every command server_info sends.
func answering(t *testing.T) *rtorrenttest.Server {
	t.Helper()

	rt := rtorrenttest.New(t)
	for method, v := range serverAnswers {
		rt.Answer(method, v)
	}

	return rt
}

// server_info says what rTorrent this is and this server's own build, in one request.
func TestServerInfoSaysWhatRTorrentThisIs(t *testing.T) {
	t.Parallel()

	rt := answering(t)
	got := session(t, rt.URL(), Options{}).Call(t, "server_info", nil)

	if got["version"] != "0.16.31" || got["libtorrent_version"] != "0.16.31" || got["hostname"] != "seedbox" || got["time"] != "2026-12-23T02:46:40Z" || got["downloads"] != float64(3) || got["rtorrent_mcp_version"] != version.Version {
		t.Errorf("server_info = %v", got)
	}
	if got["down_limit"] != nil || got["up_limit"] != float64(102400) || got["note"] != nil {
		t.Errorf("server_info = %v, want no limit down, one up, and nothing to note", got)
	}
	if calls := rt.Calls(); calls[0].Method != "system.client_version" || calls[len(calls)-1].Method != "throttle.global_up.total" {
		t.Errorf("sent %v", calls)
	}
}

// A caller rTorrent does not trust is told what rTorrent would not say, and given the rest; one that cannot reach rTorrent is told that.
func TestServerInfoSaysWhatRTorrentWouldNotTell(t *testing.T) {
	t.Parallel()

	rt := answering(t)
	rt.Safe("system.client_version", "system.library_version", "view.size")
	got := over(t, rt.SCGI(), rtorrentrpc.Options{Untrusted: true}, Options{}).Call(t, "server_info", nil)
	if got["version"] != "0.16.31" || got["downloads"] != float64(3) || got["hostname"] != nil || !strings.Contains(acctest.Str(got["note"]), "would not answer system.api_version, system.hostname,") {
		t.Errorf("server_info as an untrusted caller = %v", got)
	}

	if msg := session(t, "scgi://127.0.0.1:1", Options{}).CallErr(t, "server_info", nil); !strings.Contains(msg, "the rTorrent at scgi://127.0.0.1:1 could not be asked its version") {
		t.Errorf("an rTorrent that cannot be reached = %q", msg)
	}
}
