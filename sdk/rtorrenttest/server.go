// Package rtorrenttest is a stand-in rTorrent for tests: XML-RPC over HTTP, behind a login when a test sets one, as a seedbox serves it, and
// over SCGI on a port and a socket of its own, as rTorrent itself listens. It answers the commands a test gives it answers for, and those of
// the made-up downloads a test adds, refuses one rTorrent does not offer as rTorrent refuses it, and runs system.multicall as rTorrent's
// XML-RPC does.
//
//	rt := rtorrenttest.New(t)
//	rt.Answer("system.client_version", "0.16.31")
//	conn, err := rtorrentrpc.Dial(rt.URL(), rtorrentrpc.Options{})
package rtorrenttest

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
)

// Handler answers one command: what it returns is sent as the answer, and a *Fault as the refusal. The params are what the command was sent,
// its target first, as XML-RPC read them: text as a string, a number as an int64, bytes as a []byte, a list as a []any and a record as a
// map[string]any.
type Handler func(params []any) (any, error)

// Fault is a command refused as rTorrent refuses one: a code and its words.
type Fault struct { //nolint:errname // XML-RPC's own name for a refusal
	Code    int
	Message string
}

func (f *Fault) Error() string { return f.Message }

// Refusals a test is likely to want, as rTorrent words them.
var (
	ErrNotFound    = &Fault{Code: -500, Message: "invalid parameters: info-hash not found"}
	ErrWrongTarget = &Fault{Code: -500, Message: "invalid parameters: invalid target"}
	ErrUntrusted   = &Fault{Code: -507, Message: "Command not allowed for untrusted connections"}
)

// NotDefined is how rTorrent refuses a command it does not offer over RPC.
func NotDefined(method string) *Fault {
	return &Fault{Code: -506, Message: "method '" + method + "' not defined"}
}

// Call is one command the stand-in was sent: how, whether the caller asked to be treated as untrusted, and the login it gave over HTTP.
type Call struct {
	Method    string
	Params    []any
	Over      string // "http" or "scgi"
	Untrusted bool
	Username  string
}

// Server is a stand-in rTorrent. New starts one, and it stops when the test ends.
type Server struct {
	t      testing.TB
	http   *httptest.Server
	scgi   net.Listener
	socket net.Listener
	path   string

	mu       sync.Mutex
	handlers map[string]Handler
	safe     map[string]bool
	calls    []Call
	user     string
	password string
	// known are the commands rTorrent offers, from the generated client, which the stand-in takes no others than; reads those that change nothing
	known map[string]bool
	reads map[string]bool
	// gone are the commands this stand-in is without, as an older rTorrent is
	gone map[string]bool
	// downloads are the made-up downloads, and views the views that hold none of them (downloads.go)
	downloads []Download
	views     []string
}

// New starts a stand-in on 127.0.0.1, over HTTP at /RPC2 with no login, and over SCGI on a port and a socket.
func New(tb testing.TB) *Server {
	tb.Helper()

	s := &Server{t: tb, handlers: map[string]Handler{}, safe: map[string]bool{}, known: map[string]bool{}, reads: map[string]bool{}}
	for _, op := range rtorrent.Operations {
		s.known[op.Method], s.reads[op.Method] = true, op.Read
	}

	s.http = httptest.NewServer(http.HandlerFunc(s.serveHTTP))
	tb.Cleanup(s.http.Close)

	var lc net.ListenConfig
	var err error
	if s.scgi, err = lc.Listen(tb.Context(), "tcp", "127.0.0.1:0"); err != nil {
		tb.Fatal(err)
	}
	go s.serveSCGI(s.scgi)
	tb.Cleanup(func() { _ = s.scgi.Close() })

	// a socket's path is short enough for macOS only outside the test's own temporary folder, which is too deep
	dir, err := os.MkdirTemp("", "rt") //nolint:usetesting // see above
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })
	s.path = filepath.Join(dir, "rpc.socket")
	if s.socket, err = lc.Listen(tb.Context(), "unix", s.path); err != nil {
		tb.Fatal(err)
	}
	go s.serveSCGI(s.socket)
	tb.Cleanup(func() { _ = s.socket.Close() })

	return s
}

// URL is where the stand-in answers over HTTP.
func (s *Server) URL() string { return s.http.URL + "/RPC2" }

// SCGI is the stand-in's own port, as rTorrent's network.scgi.open_port opens one.
func (s *Server) SCGI() string { return "scgi://" + s.scgi.Addr().String() }

// Socket is the path of the stand-in's own socket, as rTorrent's network.scgi.open_local opens one.
func (s *Server) Socket() string { return s.path }

// Login has the stand-in's web server ask for a username and password, as nginx in front of a seedbox's rTorrent does.
func (s *Server) Login(user, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.user, s.password = user, password
}

// Answer has the stand-in answer a command with the same value each time it is sent.
func (s *Server) Answer(method string, v any) {
	s.Handle(method, func([]any) (any, error) { return v, nil })
}

// Refuse has the stand-in refuse a command each time it is sent.
func (s *Server) Refuse(method string, f *Fault) {
	s.Handle(method, func([]any) (any, error) { return nil, f })
}

// Handle has the stand-in answer a command as h does. A command rTorrent does not offer is a mistake in the test, which fails it.
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.known[method] {
		s.t.Errorf("rtorrenttest: %s is no command rTorrent offers over RPC", method)
	}
	s.handlers[method] = h
}

// Without has the stand-in offer none of the commands named, as an rTorrent older than the client was made for does: one asked on its own is
// refused as not defined, and one asked within a multicall as a command that does not exist.
func (s *Server) Without(methods ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.gone == nil {
		s.gone = map[string]bool{}
	}
	for _, m := range methods {
		s.gone[m] = true
	}
}

// NoSuchCommand is how rTorrent refuses a multicall that names a command it does not have.
func NoSuchCommand(method string) *Fault {
	return &Fault{Code: -500, Message: `Command "` + method + `" does not exist.`}
}

// Safe marks the commands a caller that asked to be treated as untrusted may run, as rTorrent marks the ones it lets one run.
func (s *Server) Safe(methods ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, m := range methods {
		s.safe[m] = true
	}
}

// Calls are the commands the stand-in was sent, in order, each command of a multicall on its own.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]Call(nil), s.calls...)
}

// serveHTTP answers a POST to /RPC2, after the login where one is set.
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	user, password := s.user, s.password
	s.mu.Unlock()

	given, givenPassword, _ := r.BasicAuth()
	if user != "" && (given != user || givenPassword != password) {
		w.Header().Set("WWW-Authenticate", `Basic realm="rTorrent"`)
		http.Error(w, "401 Authorization Required", http.StatusUnauthorized)

		return
	}
	if r.URL.Path != "/RPC2" {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><body>ruTorrent</body></html>")

		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "405 Not Allowed", http.StatusMethodNotAllowed)

		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}
	w.Header().Set("Content-Type", "text/xml")
	_, _ = w.Write(s.process(body, Call{Over: "http", Username: given}))
}

// serveSCGI answers every connection to l as rTorrent does: one call, then it hangs up.
func (s *Server) serveSCGI(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()

			headers, body, err := readSCGI(bufio.NewReader(conn))
			if err != nil {
				return
			}
			answer := s.process(body, Call{Over: "scgi", Untrusted: headers["UNTRUSTED_CONNECTION"] == "1"})
			_, _ = fmt.Fprintf(conn, "Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: %d\r\n\r\n", len(answer))
			_, _ = conn.Write(answer)
		}()
	}
}

// readSCGI reads a request as SCGI frames it: the length of the headers, a colon, the headers as names and values each ended by a zero byte,
// a comma, then CONTENT_LENGTH bytes of body.
func readSCGI(r *bufio.Reader) (headers map[string]string, body []byte, err error) {
	size, err := r.ReadString(':')
	if err != nil {
		return nil, nil, err
	}
	n, err := strconv.Atoi(strings.TrimSuffix(size, ":"))
	if err != nil {
		return nil, nil, fmt.Errorf("the headers' length %q is not a number", size)
	}
	raw := make([]byte, n+1)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, nil, err
	}
	if raw[n] != ',' {
		return nil, nil, errors.New("the headers do not end in a comma")
	}

	headers = map[string]string{}
	parts := bytes.Split(raw[:n], []byte{0})
	for i := 0; i+1 < len(parts); i += 2 {
		headers[string(parts[i])] = string(parts[i+1])
	}
	length, err := strconv.Atoi(headers["CONTENT_LENGTH"])
	if err != nil {
		return nil, nil, errors.New("CONTENT_LENGTH is missing or not a number")
	}
	body = make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, nil, err
	}

	return headers, body, nil
}

// process answers one request: a command, or a multicall of them.
func (s *Server) process(body []byte, how Call) []byte {
	method, params, err := readCall(body)
	if err != nil {
		return fault(&Fault{Code: -503, Message: err.Error()})
	}

	if method != "system.multicall" {
		v, err := s.run(method, params, how)
		if err != nil {
			return fault(err)
		}

		return answerOf(v)
	}

	// each command answers a list of its one value, or the record of its refusal
	calls, ok := first(params).([]any)
	if !ok {
		return fault(&Fault{Code: -501, Message: "system.multicall takes a list of calls"})
	}
	out := make([]any, 0, len(calls))
	for _, c := range calls {
		v, err := s.runOne(c, how)
		if err != nil {
			f := asFault(err)
			out = append(out, map[string]any{"faultCode": int64(f.Code), "faultString": f.Message})

			continue
		}
		out = append(out, []any{v})
	}

	return answerOf(out)
}

// runOne is one command of a multicall: a record of its name and its params.
func (s *Server) runOne(call any, how Call) (any, error) {
	m, isRecord := call.(map[string]any)
	name, named := m["methodName"].(string)
	args, listed := m["params"].([]any)
	if !isRecord || !named || !listed {
		return nil, &Fault{Code: -501, Message: "system.multicall: a call is a record of its methodName and params"}
	}

	return s.run(name, args, how)
}

// run is one command: noted, then answered by its handler, or refused as rTorrent would.
func (s *Server) run(method string, params []any, how Call) (any, error) {
	s.mu.Lock()
	how.Method, how.Params = method, params
	s.calls = append(s.calls, how)
	h, handled := s.handlers[method]
	known, safe := s.known[method] && !s.gone[method], s.safe[method]
	s.mu.Unlock()

	switch {
	case !known:
		return nil, NotDefined(method)
	case how.Untrusted && !safe:
		return nil, ErrUntrusted
	case handled:
		return h(params)
	}

	if v, answered, err := s.held(method, params); answered {
		return v, err
	}
	s.t.Errorf("rtorrenttest: the stand-in was sent %s, which the test gave no answer for", method)

	return nil, &Fault{Code: -500, Message: "the stand-in has no answer for " + method}
}

// first is the first of a list, or nil.
func first(list []any) any {
	if len(list) == 0 {
		return nil
	}

	return list[0]
}

// asFault is an error as the refusal it sends.
func asFault(err error) *Fault {
	if f, ok := errors.AsType[*Fault](err); ok {
		return f
	}

	return &Fault{Code: -500, Message: err.Error()}
}

// fault is a refusal as XML-RPC writes it.
func fault(err error) []byte {
	f := asFault(err)
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><methodResponse><fault>`)
	writeValue(&b, map[string]any{"faultCode": int64(f.Code), "faultString": f.Message})
	b.WriteString(`</fault></methodResponse>`)

	return b.Bytes()
}

// answerOf is an answer as XML-RPC writes it.
func answerOf(v any) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><methodResponse><params><param>`)
	writeValue(&b, v)
	b.WriteString(`</param></params></methodResponse>`)

	return b.Bytes()
}
