package rtorrentrpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// hash is a download's info hash as rTorrent writes one.
const hash = "0123456789ABCDEF0123456789ABCDEF01234567"

// dial is a connection to address that fails the test if it cannot be made.
func dial(t *testing.T, address string, opts rtorrentrpc.Options) *rtorrentrpc.Conn {
	t.Helper()

	conn, err := rtorrentrpc.Dial(address, opts)
	if err != nil {
		t.Fatal(err)
	}

	return conn
}

// written is a log that keeps what it is sent, for a test to read.
type written struct {
	mu    sync.Mutex
	lines []string
}

func (w *written) Debugf(format string, args ...any) { w.add(format, args...) }
func (w *written) Tracef(format string, args ...any) { w.add(format, args...) }

func (w *written) add(format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.lines = append(w.lines, fmt.Sprintf(format, args...))
}

func (w *written) text() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return strings.Join(w.lines, "\n")
}

func TestDialReadsEveryKindOfAddress(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ address, want string }{
		{"http://seedbox.example.net:8000", "http://seedbox.example.net:8000/RPC2"},
		{"https://seedbox.example.net/rutorrent/RPC2", "https://seedbox.example.net/rutorrent/RPC2"},
		{"  https://someone:s3cret@seedbox.example.net/RPC2  ", "https://seedbox.example.net/RPC2"},
		{"scgi://127.0.0.1:5000", "scgi://127.0.0.1:5000"},
		{"scgi:///run/rtorrent/rpc.socket", "scgi:///run/rtorrent/rpc.socket"},
		{"unix:///run/rtorrent/rpc.socket", "unix:///run/rtorrent/rpc.socket"},
		{"/run/rtorrent/rpc.socket", "unix:///run/rtorrent/rpc.socket"},
	} {
		conn, err := rtorrentrpc.Dial(tc.address, rtorrentrpc.Options{})
		if err != nil {
			t.Errorf("Dial(%q): %v", tc.address, err)

			continue
		}
		if conn.Address != tc.want {
			t.Errorf("Dial(%q) is at %q, want %q", tc.address, conn.Address, tc.want)
		}
	}
}

func TestDialRefusesAnAddressItCannotUse(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		address string
		opts    rtorrentrpc.Options
		want    string
	}{
		{"", rtorrentrpc.Options{}, "address is required"},
		{"ftp://seedbox.example.net", rtorrentrpc.Options{}, "is not http://"},
		{"http:///RPC2", rtorrentrpc.Options{}, "names no host"},
		{"http://seedbox.example.net/%zz", rtorrentrpc.Options{}, "does not read"},
		{"scgi://", rtorrentrpc.Options{}, "names no host or socket"},
		{"scgi://127.0.0.1:5000", rtorrentrpc.Options{Username: "someone"}, "has no login"},
		{"scgi://someone:s3cret@127.0.0.1:5000", rtorrentrpc.Options{}, "has no login"},
	} {
		_, err := rtorrentrpc.Dial(tc.address, tc.opts)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Dial(%q) = %v, want an error saying %q", tc.address, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("Dial(%q) says the password: %v", tc.address, err)
		}
	}
}

// Every way rTorrent is reached carries a call: over HTTP, its own port, and its socket however it is written.
func TestACallIsAnsweredOverEveryWayRTorrentIsReached(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("system.client_version", "0.16.31")

	for _, address := range []string{rt.URL(), rt.SCGI(), rt.Socket(), "scgi://" + rt.Socket(), "unix://" + rt.Socket()} {
		var got string
		if err := dial(t, address, rtorrentrpc.Options{}).Call(t.Context(), "system.client_version", []any{""}, &got); err != nil || got != "0.16.31" {
			t.Errorf("over %s: answered %q (%v), want 0.16.31", address, got, err)
		}
	}

	over := map[string]int{}
	for _, c := range rt.Calls() {
		over[c.Over]++
	}
	if over["http"] != 1 || over["scgi"] != 4 {
		t.Errorf("the calls came %v, want one over HTTP and four over SCGI", over)
	}
}

// A call over SCGI is traced as one over HTTP is: what was sent, and what came back, cut short where it is long.
func TestACallOverSCGIIsTraced(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("system.client_version", "0.16.31")
	rt.Answer("d.name", strings.Repeat("n", 10<<10))
	log := &written{}
	conn := dial(t, rt.SCGI(), rtorrentrpc.Options{Log: log})
	if err := conn.Call(t.Context(), "system.client_version", []any{""}, nil); err != nil {
		t.Fatal(err)
	}
	if err := conn.Call(t.Context(), "d.name", []any{hash}, nil); err != nil {
		t.Fatal(err)
	}

	traced := log.text()
	for _, want := range []string{"rTorrent SCGI call to", "<methodName>system.client_version</methodName>", "rTorrent SCGI answer from", "Status: 200 OK", "0.16.31", "bytes more, not shown"} {
		if !strings.Contains(traced, want) {
			t.Errorf("the trace does not say %q:\n%s", want, traced)
		}
	}
	if len(traced) > 20<<10 {
		t.Errorf("a long answer is traced whole: %d bytes", len(traced))
	}
}

func TestTheLoginIsSentToTheWebServer(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Login("someone", "s3cret")
	rt.Answer("system.client_version", "0.16.31")

	// given as options, and written into the address
	withOptions := dial(t, rt.URL(), rtorrentrpc.Options{Username: "someone", Password: "s3cret"})
	inAddress := dial(t, strings.Replace(rt.URL(), "http://", "http://someone:s3cret@", 1), rtorrentrpc.Options{})
	for _, conn := range []*rtorrentrpc.Conn{withOptions, inAddress} {
		if err := conn.Call(t.Context(), "system.client_version", []any{""}, nil); err != nil {
			t.Errorf("with the login: %v", err)
		}
		if strings.Contains(conn.Address, "s3cret") {
			t.Errorf("the connection is shown as %s, password and all", conn.Address)
		}
	}
	for _, c := range rt.Calls() {
		if c.Username != "someone" {
			t.Errorf("a call came with the login %q, want someone", c.Username)
		}
	}

	// a wrong one is refused by the web server, and said so
	log := &written{}
	err := dial(t, rt.URL(), rtorrentrpc.Options{Username: "someone", Password: "wr0ng-pw", Log: log}).Call(t.Context(), "system.client_version", []any{""}, nil)
	if se, ok := errors.AsType[*httpc.StatusError](err); !ok || se.StatusCode != http.StatusUnauthorized || !strings.Contains(err.Error(), "check the username and password") {
		t.Errorf("a wrong password answered %v, want a 401 that says to check the login", err)
	}
	if strings.Contains(err.Error(), "wr0ng-pw") || strings.Contains(log.text(), "wr0ng-pw") {
		t.Error("the password is in the error or the log")
	}
}

// A web server that is not rTorrent's, or that fails, is said to be so.
func TestAWebServerThatIsNotRTorrentIsSaidToBe(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	page := strings.TrimSuffix(rt.URL(), "/RPC2") + "/rutorrent/"
	if err := dial(t, page, rtorrentrpc.Options{}).Call(t.Context(), "system.client_version", []any{""}, nil); err == nil || !strings.Contains(err.Error(), "/RPC2") {
		t.Errorf("a web page answered %v, want an error pointing at /RPC2", err)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "502 Bad Gateway: rTorrent is not running", http.StatusBadGateway)
	}))
	t.Cleanup(failing.Close)
	err := dial(t, failing.URL, rtorrentrpc.Options{}).Call(t.Context(), "system.client_version", []any{""}, nil)
	if se, ok := errors.AsType[*httpc.StatusError](err); !ok || se.StatusCode != http.StatusBadGateway || !strings.Contains(err.Error(), "rTorrent is not running") {
		t.Errorf("a failing web server answered %v, want its status and words", err)
	}
}

// Every kind of argument reaches rTorrent as a kind it reads, a list of Arguments laid out as arguments of their own.
func TestEveryKindOfArgumentReachesRTorrentAsOneItReads(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	var got []any
	rt.Handle("load.raw_start", func(params []any) (any, error) {
		got = params

		return 0, nil
	})

	var nothing *string
	params := []any{"", "text <&>", 42, int64(-7), uint8(9), true, false, 3.0, nothing, []string{"a", "b"}, map[string]any{"b": 2, "a": "one"}, rtorrentrpc.Raw("d8:announce"), rtorrentrpc.Arguments{"d.custom1.set=films", int64(5)}}
	if err := dial(t, rt.SCGI(), rtorrentrpc.Options{}).Call(t.Context(), "load.raw_start", params, nil); err != nil {
		t.Fatal(err)
	}

	want := []any{"", "text <&>", int64(42), int64(-7), int64(9), int64(1), int64(0), int64(3), "", []any{"a", "b"}, map[string]any{"a": "one", "b": int64(2)}, []byte("d8:announce"), "d.custom1.set=films", int64(5)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rTorrent was sent\n%v\nwant\n%v", got, want)
	}
}

// An argument rTorrent cannot read is refused before anything is sent.
func TestAnArgumentRTorrentCannotReadIsNeverSent(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	deep := any("bottom")
	for range 40 {
		deep = []any{deep}
	}

	for _, tc := range []struct {
		name  string
		param any
		want  string
	}{
		{"a fraction", 1.5, "not a whole number"},
		{"a number too large", uint64(math.MaxUint64), "larger than"},
		{"a float too large", math.Pow(2, 63), "not a whole number"},
		{"a channel", make(chan int), "cannot be sent"},
		{"a record named by numbers", map[int]string{1: "a"}, "names must be text"},
		{"a record holding a fraction", map[string]any{"ratio": 1.5}, "not a whole number"},
		{"a value nested too deep", deep, "nests too deep"},
	} {
		err := dial(t, rt.SCGI(), rtorrentrpc.Options{}).Call(t.Context(), "d.custom1.set", []any{hash, tc.param}, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}
	if calls := rt.Calls(); len(calls) != 0 {
		t.Errorf("rTorrent was sent %d calls, want none", len(calls))
	}
}

// Every kind of answer rTorrent gives is read, and decoded as JSON would decode it.
func TestEveryKindOfAnswerIsRead(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("d.multicall2", []any{[]any{hash, "alpha.bin", int64(1048576), []byte("bytes")}, []any{}})
	rt.Answer("dht.statistics", map[string]any{"active": int64(0), "dht": "disable"})
	rt.Answer("d.size_bytes", int64(1048576))
	rt.Answer("d.start", nil)
	conn := dial(t, rt.URL(), rtorrentrpc.Options{})

	var rows [][]any
	if err := conn.Call(t.Context(), "d.multicall2", []any{"", "main", "d.hash="}, &rows); err != nil || fmt.Sprint(rows) != fmt.Sprint([][]any{{hash, "alpha.bin", 1048576.0, "bytes"}, {}}) {
		t.Errorf("d.multicall2 answered %v (%v)", rows, err)
	}
	var stats map[string]any
	if err := conn.Call(t.Context(), "dht.statistics", []any{""}, &stats); err != nil || stats["dht"] != "disable" || stats["active"] != 0.0 {
		t.Errorf("dht.statistics answered %v (%v)", stats, err)
	}
	var size int64
	if err := conn.Call(t.Context(), "d.size_bytes", []any{hash}, &size); err != nil || size != 1048576 {
		t.Errorf("d.size_bytes answered %d (%v)", size, err)
	}
	// a command that answers nothing answers 0
	var void int
	if err := conn.Call(t.Context(), "d.start", []any{hash}, &void); err != nil || void != 0 {
		t.Errorf("d.start answered %d (%v)", void, err)
	}

	// an answer that does not fit what it is decoded into
	var name int
	if err := conn.Call(t.Context(), "d.multicall2", []any{"", "main"}, &name); err == nil || !strings.Contains(err.Error(), "does not fit") {
		t.Errorf("a list decoded into a number gave %v, want an error that it does not fit", err)
	}
}

// A refusal is a *client.CallError, named for what went wrong where rTorrent's code or words say.
func TestARefusalIsNamedForWhatWentWrong(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	conn := dial(t, rt.SCGI(), rtorrentrpc.Options{})

	for _, tc := range []struct {
		fault *rtorrenttest.Fault
		want  string
	}{
		{rtorrenttest.ErrNotFound, "ENOENT"},
		{&rtorrenttest.Fault{Code: -500, Message: "Object operator [mode] could not find element"}, "ENOENT"},
		{rtorrenttest.ErrWrongTarget, "EINVAL"},
		{&rtorrenttest.Fault{Code: -501, Message: "Wrong object type: expected: value actual: list"}, "EINVAL"},
		{&rtorrenttest.Fault{Code: -503, Message: "the call does not parse"}, "EINVAL"},
		{rtorrenttest.ErrUntrusted, "EACCES"},
		{&rtorrenttest.Fault{Code: -509, Message: "Content size exceeds maximum XML-RPC limit"}, "E2BIG"},
		{&rtorrenttest.Fault{Code: -500, Message: "Could not open file"}, ""},
	} {
		rt.Refuse("d.name", tc.fault)
		err := conn.Call(t.Context(), "d.name", []any{hash}, nil)
		ce, ok := errors.AsType[*client.CallError](err)
		if !ok {
			t.Errorf("%q answered %v, want a *client.CallError", tc.fault.Message, err)

			continue
		}
		if ce.ErrName != tc.want || ce.Code != tc.fault.Code || ce.Message != tc.fault.Message || ce.Method != "d.name" {
			t.Errorf("%q is %+v, want it named %q with its code and words", tc.fault.Message, ce, tc.want)
		}
		if client.IsNotFound(err) != (tc.want == "ENOENT") {
			t.Errorf("%q: IsNotFound is %t", tc.fault.Message, client.IsNotFound(err))
		}
	}

	// a command rTorrent does not have
	err := conn.Call(t.Context(), "d.no_such_command", []any{hash}, nil)
	if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.ErrName != "ENOSYS" {
		t.Errorf("a command rTorrent does not have answered %v, want ENOSYS", err)
	}
}

// A caller that asks over SCGI to be treated as untrusted is, and is refused what rTorrent does not let such a caller run.
func TestAnUntrustedCallerIsSaidToBeOverSCGI(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("d.name", "alpha.bin")
	rt.Answer("execute.capture", "")
	rt.Safe("d.name")
	conn := dial(t, rt.SCGI(), rtorrentrpc.Options{Untrusted: true})

	if err := conn.Call(t.Context(), "d.name", []any{hash}, nil); err != nil {
		t.Errorf("a safe command: %v", err)
	}
	err := conn.Call(t.Context(), "execute.capture", []any{"", "sh", "-c", "id"}, nil)
	if ce, ok := errors.AsType[*client.CallError](err); !ok || ce.ErrName != "EACCES" {
		t.Errorf("running a program answered %v, want it refused as EACCES", err)
	}
	for _, c := range rt.Calls() {
		if !c.Untrusted {
			t.Errorf("%s was not sent as untrusted", c.Method)
		}
	}
}

// A call that is not answered in time is given up on, whichever way it was sent.
func TestACallNotAnsweredInTimeIsGivenUpOn(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	rt.Handle("d.check_hash", func([]any) (any, error) {
		<-release

		return 0, nil
	})

	for _, address := range []string{rt.URL(), rt.SCGI()} {
		start := time.Now()
		err := dial(t, address, rtorrentrpc.Options{Timeout: 100 * time.Millisecond}).Call(t.Context(), "d.check_hash", []any{hash}, nil)
		if err == nil || time.Since(start) > 5*time.Second {
			t.Errorf("over %s: %v after %s, want it given up on at once", address, err, time.Since(start))
		}
	}

	// and when the caller gives up first
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := dial(t, rt.SCGI(), rtorrentrpc.Options{}).Call(ctx, "d.check_hash", []any{hash}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a call given up on answered %v, want context.Canceled", err)
	}
}

// What rTorrent answers is handed on when asked, by the command it answered.
func TestAnswersAreHandedOnWhenAsked(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("system.client_version", "0.16.31")
	rt.Answer("d.size_bytes", int64(7))
	var heard []string
	conn := dial(t, rt.URL(), rtorrentrpc.Options{Answers: func(method string, answer json.RawMessage) { heard = append(heard, method+" "+string(answer)) }})

	if err := conn.Call(t.Context(), "system.client_version", []any{""}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Multicall(t.Context(), []rtorrentrpc.Request{{Method: "d.size_bytes", Params: []any{hash}}}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{`system.client_version "0.16.31"`, "d.size_bytes 7"}; fmt.Sprint(heard) != fmt.Sprint(want) {
		t.Errorf("heard %q, want %q: each command, and not system.multicall", heard, want)
	}
}

// A multicall answers each command on its own, refusals among them.
func TestAMulticallAnswersEachCommandOnItsOwn(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("d.name", "alpha.bin")
	rt.Refuse("d.size_bytes", rtorrenttest.ErrNotFound)
	conn := dial(t, rt.SCGI(), rtorrentrpc.Options{})

	var name string
	var size int64
	errs, err := conn.Multicall(t.Context(), []rtorrentrpc.Request{
		{Method: "d.name", Params: []any{hash}},
		{Method: "d.size_bytes", Params: []any{hash}},
		{Method: "d.no_such_command", Params: []any{hash}},
	}, []any{&name, &size, nil})
	if err != nil {
		t.Fatal(err)
	}
	if errs[0] != nil || name != "alpha.bin" {
		t.Errorf("d.name answered %q (%v)", name, errs[0])
	}
	if !client.IsNotFound(errs[1]) {
		t.Errorf("d.size_bytes answered %v, want not found", errs[1])
	}
	if ce, ok := errors.AsType[*client.CallError](errs[2]); !ok || ce.ErrName != "ENOSYS" || ce.Method != "d.no_such_command" {
		t.Errorf("a command rTorrent does not have answered %v, want ENOSYS for it", errs[2])
	}
	if calls := rt.Calls(); len(calls) != 3 || calls[0].Method != "d.name" || fmt.Sprint(calls[0].Params) != "["+hash+"]" {
		t.Errorf("rTorrent ran %+v, want the three commands, each with its own arguments", calls)
	}

	// what cannot be sent at all
	if _, err := conn.Multicall(t.Context(), []rtorrentrpc.Request{{Method: "d.name"}}, []any{}); err == nil {
		t.Error("a request and no place to decode it gave no error")
	}
	if _, err := conn.Multicall(t.Context(), []rtorrentrpc.Request{{Params: []any{hash}}}, nil); err == nil {
		t.Error("a request naming no command gave no error")
	}
}

// The generated client runs over the connection as it is.
func TestTheGeneratedClientRunsOverTheConnection(t *testing.T) {
	t.Parallel()

	rt := rtorrenttest.New(t)
	rt.Answer("d.name", "alpha.bin")
	rt.Answer("d.multicall2", []any{[]any{hash, "alpha.bin"}})
	c, err := rtorrent.New(dial(t, rt.URL(), rtorrentrpc.Options{}))
	if err != nil {
		t.Fatal(err)
	}

	name, err := c.DName(t.Context(), hash)
	if err != nil || name.Answer == nil || *name.Answer != "alpha.bin" {
		t.Errorf("DName answered %+v (%v)", name, err)
	}
	rows, err := c.DMulticall2(t.Context(), "", rtorrentrpc.Arguments{"main", "d.hash=", "d.name="})
	if err != nil || len(rows.Answer) != 1 || rows.Answer[0][1] != "alpha.bin" {
		t.Errorf("DMulticall2 answered %+v (%v)", rows, err)
	}
	if calls := rt.Calls(); fmt.Sprint(calls[1].Params) != "[ main d.hash= d.name=]" {
		t.Errorf("d.multicall2 was sent %q, want the view and commands laid out as arguments", calls[1].Params)
	}
}
