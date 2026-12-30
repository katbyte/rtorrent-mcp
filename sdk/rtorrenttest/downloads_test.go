package rtorrenttest_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

const hash = "0123456789ABCDEF0123456789ABCDEF01234567"

// standIn is a stand-in holding one made-up download with a file, a tracker and a peer, and a connection to it.
func standIn(t *testing.T) *rtorrentrpc.Conn {
	t.Helper()

	rt := rtorrenttest.New(t)
	rt.Add(rtorrenttest.Download{
		Hash:     hash,
		Fields:   map[string]any{"d.name": "alpha.iso", "d.custom=label": "linux"},
		Files:    []map[string]any{{"f.path": "one.iso"}, {"f.path": "two.iso"}},
		Trackers: []map[string]any{{"t.url": "https://tracker.example.net/announce"}},
		Peers:    []map[string]any{{"p.id": "2D6C74", "p.address": "192.0.2.7"}},
	})
	conn, err := rtorrentrpc.Dial(rt.URL(), rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}

	return conn
}

// A command is run on a download by its hash in any case, and on one of its files, trackers or peers by the target rTorrent names it by, as given
// what it was given. A .set is read back by the command it sets, and any other change is taken.
func TestACommandIsRunOnWhatItsTargetNames(t *testing.T) {
	t.Parallel()

	conn := standIn(t)
	for _, c := range []struct {
		method string
		params []any
		want   any
	}{
		{"d.name", []any{"0123456789abcdef0123456789abcdef01234567"}, "alpha.iso"},
		{"d.custom", []any{hash, "label"}, "linux"},
		{"f.path", []any{hash + ":f1"}, "two.iso"},
		{"f.priority.set", []any{hash + ":f1", 2}, float64(0)},
		{"f.priority", []any{hash + ":f1"}, float64(2)},
		{"d.custom.set", []any{hash, "seen", "yes"}, float64(0)},
		{"d.custom", []any{hash, "seen"}, "yes"},
		{"d.start", []any{hash}, float64(0)},
		{"t.url", []any{hash + ":t0"}, "https://tracker.example.net/announce"},
		{"p.address", []any{hash + ":p2D6C74"}, "192.0.2.7"},
	} {
		var got any
		if err := conn.Call(t.Context(), c.method, c.params, &got); err != nil || got != c.want {
			t.Errorf("%s %v = %v (%v), want %v", c.method, c.params, got, err, c.want)
		}
	}
}

// A target naming nothing the download has is refused as rTorrent refuses it, and a hash it does not hold as rTorrent says it does not.
func TestATargetNamingNothingIsRefusedAsRTorrentRefusesIt(t *testing.T) {
	t.Parallel()

	conn := standIn(t)
	for _, c := range []struct {
		method, target string
		want           *rtorrenttest.Fault
	}{
		{"f.path", hash + ":f2", rtorrenttest.ErrWrongTarget},
		{"f.path", hash + ":fx", rtorrenttest.ErrWrongTarget},
		{"t.url", hash + ":f0", rtorrenttest.ErrWrongTarget},
		{"p.address", hash + ":p000000", rtorrenttest.ErrWrongTarget},
		{"f.path", hash, rtorrenttest.ErrWrongTarget},
		{"d.name", hash + ":f0", rtorrenttest.ErrWrongTarget},
		{"d.name", "FEDCBA9876543210FEDCBA9876543210FEDCBA98", rtorrenttest.ErrNotFound},
		{"f.multicall", "FEDCBA9876543210FEDCBA9876543210FEDCBA98", rtorrenttest.ErrNotFound},
	} {
		var got any
		err := conn.Call(t.Context(), c.method, []any{c.target, "", "f.path="}, &got)
		if c.method != "f.multicall" {
			err = conn.Call(t.Context(), c.method, []any{c.target}, &got)
		}
		if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.Message != c.want.Message {
			t.Errorf("%s on %s = %v, want %q", c.method, c.target, err, c.want.Message)
		}
	}
}

// A multicall's commands are each its name and =, with what it is given after; one without = is refused as rTorrent refuses it.
func TestAMulticallCommandIsWrittenAsRTorrentWritesIt(t *testing.T) {
	t.Parallel()

	conn := standIn(t)
	var rows [][]any
	if err := conn.Call(t.Context(), "d.multicall2", []any{"", "main", "d.name=", "d.custom=label"}, &rows); err != nil || len(rows) != 1 || rows[0][0] != "alpha.iso" || rows[0][1] != "linux" {
		t.Errorf("d.multicall2 = %v (%v)", rows, err)
	}

	err := conn.Call(t.Context(), "d.multicall2", []any{"", "main", "d.name"}, &rows)
	if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.Message != "Could not find '=' in command 'd.name'." {
		t.Errorf("a command without = = %v", err)
	}
}

// A stand-in without a command refuses it as an older rTorrent does: as not defined when it is run, and as one that does not exist when a multicall
// names it.
func TestAStandInWithoutACommandRefusesItAsAnOlderRTorrentDoes(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Without("t.url")
	rt.Add(rtorrenttest.Download{Hash: hash, Trackers: []map[string]any{{"t.url": "https://tracker.example.net/announce", "t.is_enabled": 1}}})
	conn, err := rtorrentrpc.Dial(rt.URL(), rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}

	var got any
	if err := conn.Call(t.Context(), "t.url", []any{hash + ":t0"}, &got); err == nil || !strings.Contains(err.Error(), "'t.url' not defined") {
		t.Errorf("a command the stand-in is without, run = %v", err)
	}
	if err := conn.Call(t.Context(), "t.multicall", []any{hash, "", "t.is_enabled=", "t.url="}, &got); err == nil || !strings.Contains(err.Error(), `Command "t.url" does not exist`) {
		t.Errorf("a command the stand-in is without, in a multicall = %v", err)
	}
	if err := conn.Call(t.Context(), "t.multicall", []any{hash, "", "t.is_enabled="}, &got); err != nil {
		t.Errorf("a multicall of what the stand-in has = %v", err)
	}
}
