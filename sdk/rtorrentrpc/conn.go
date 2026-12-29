// Package rtorrentrpc is the connection an rTorrent is talked to through, which the generated client in sdk/rtorrent sends every command
// over. It is written by hand, where the commands are generated, because how an rTorrent is reached is not in its source's list of commands.
//
//	conn, err := rtorrentrpc.Dial("http://seedbox.example.net:8000/RPC2", rtorrentrpc.Options{Username: "seeder", Password: pw})
//	c, err := rtorrent.New(conn)
//	name, err := c.DName(ctx, hash)
//
// rTorrent speaks XML-RPC over SCGI, on a port or a socket of its own (scgi://host:5000, or a path). Most are reached through a web server in
// front of that, often behind a login (http:// or https://, ending in the path it serves rTorrent at, usually /RPC2). Each call is one request.
//
// Every command takes first what it is run on, then its own arguments. A []any among the arguments is a list of them, each sent as one of its
// own, which is what d.multicall2 and load.start take; a list of any other type is sent as one argument that is a list. Raw is sent as bytes.
//
// A call rTorrent refuses answers a *client.CallError with its fault code and its words, named ENOENT for a download it does not have, EINVAL
// for arguments it will not take, EACCES for a command it does not let this caller run and ENOSYS for one it does not have.
package rtorrentrpc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/pandorest/client"
)

// MaxAnswer is the most of an answer that is read: a d.multicall2 of a few thousand downloads with many fields each comes to a few MB.
const MaxAnswer = 64 << 20

// DefaultTimeout is how long a call has to be answered when Options give none.
const DefaultTimeout = 60 * time.Second

// Options are how a connection is made. The zero value talks to an rTorrent with no login.
type Options struct {
	// Username and Password are the login of the web server in front of rTorrent, sent with every request over HTTP. rTorrent's own SCGI
	// port has no login, and they are refused for it.
	Username string
	Password string
	// TLS is how an https server's certificate is checked; nil is Go's own.
	TLS *tls.Config
	// Untrusted asks rTorrent, over SCGI, to run only what it marks safe for a caller it does not trust: no command that runs a program or
	// makes others. Over HTTP the web server in front says so, if anything does.
	Untrusted bool
	// Timeout is how long one call has to be answered; 0 is DefaultTimeout.
	Timeout time.Duration
	// Log is where each exchange is traced, with the password hidden. Nil logs nothing.
	Log httpc.Logger
	// Answers, when set, is handed every answer rTorrent gives, by the command it answered, as JSON: how a live suite notes what each command
	// answers, for the generated client's types
	Answers func(method string, answer json.RawMessage)
}

// Conn is a connection to one rTorrent. It is safe for any number of calls at once.
type Conn struct {
	// Address is where calls are sent, with any password taken out, for a person to read
	Address string

	// send sends a call and hands rTorrent's answer to read as it arrives; its error is the connection's or the web server's, not the answer's
	send    func(ctx context.Context, body []byte, read func(answer io.Reader)) error
	timeout time.Duration
	answers func(method string, answer json.RawMessage)
}

// Dial is a connection to the rTorrent at address: http:// or https:// for one behind a web server, scgi://host:port for its own port, or
// scgi:// or unix:// and a path, or a path alone, for its socket. Nothing is sent until the first call.
func Dial(address string, opts Options) (*Conn, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, errors.New("rTorrent's address is required")
	}
	c := &Conn{timeout: opts.Timeout, answers: opts.Answers}
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}

	if strings.HasPrefix(address, "/") {
		address = "unix://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("rTorrent's address %q does not read: %w", httpc.RedactURL(address), err)
	}

	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return nil, fmt.Errorf("rTorrent's address %q names no host", httpc.RedactURL(address))
		}
		if u.User != nil {
			// a login written into the address is taken as the login, and kept out of what is shown
			if opts.Username == "" {
				opts.Username = u.User.Username()
			}
			if pw, ok := u.User.Password(); ok && opts.Password == "" {
				opts.Password = pw
			}
			u.User = nil
		}
		if u.Path == "" {
			u.Path = "/RPC2"
		}
		c.Address = u.String()
		c.send = overHTTP(u.String(), opts)
	case "scgi", "unix":
		if opts.Username != "" || opts.Password != "" || u.User != nil {
			return nil, errors.New("rTorrent's own SCGI port has no login: a username and password go to the web server in front of it, at an http:// or https:// address")
		}
		network, where := "tcp", u.Host
		if u.Scheme == "unix" || u.Host == "" {
			network, where = "unix", u.Path
		}
		if where == "" {
			return nil, fmt.Errorf("rTorrent's address %q names no host or socket", address)
		}
		c.Address = u.Scheme + "://" + u.Host + u.Path
		c.send = overSCGI(network, where, opts)
	default:
		return nil, fmt.Errorf("rTorrent's address %q is not http://, https://, scgi:// or unix://", httpc.RedactURL(address))
	}

	return c, nil
}

// Call sends one command and decodes what rTorrent answers into what into points at, or leaves it alone for nil. A refusal is a
// *client.CallError; a connection that failed is any other error.
func (c *Conn) Call(ctx context.Context, method string, params []any, into any) error {
	var data []byte
	if err := c.exchange(ctx, method, params, func(s *scanner) (err error) { data, err = s.value(); return err }); err != nil {
		return err
	}

	return c.take(method, data, into)
}

// exchange sends one command, and hands rTorrent's answer to read as it arrives, from the value it answered with. A refusal is the command's
// CallError. What the connection says goes before what read does: an answer cut off by the connection is the connection's failing.
func (c *Conn) exchange(ctx context.Context, method string, params []any, read func(s *scanner) error) error {
	body, err := request(method, params)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var unread error
	if err := c.send(ctx, body, func(r io.Reader) {
		s := newScanner(r)
		if unread = s.response(); unread == nil {
			unread = read(s)
		}
	}); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	if unread != nil {
		if f, ok := errors.AsType[*Fault](unread); ok {
			return callError(method, f)
		}

		return fmt.Errorf("%s: %w", method, unread)
	}

	return nil
}

// take hands a command's answer, as JSON, to Options.Answers, then decodes it into what into points at.
func (c *Conn) take(method string, data []byte, into any) error {
	if c.answers != nil {
		c.answers(method, data)
	}

	return decode(method, data, into)
}

// decode puts an answer, as JSON, into what into points at.
func decode(method string, data []byte, into any) error {
	if into == nil {
		return nil
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s: the answer does not fit: %w", method, err)
	}

	return nil
}

// faultNames are what each of rTorrent's faults is named, where its code says: the names a caller tells refusals apart by.
var faultNames = map[int]string{
	-501: "EINVAL", // a value of the wrong type
	-503: "EINVAL", // a call that does not parse
	-506: "ENOSYS", // a command rTorrent does not have, or does not offer over RPC
	-507: "EACCES", // a command it does not let a caller it does not trust run
	-509: "E2BIG",  // an answer larger than rTorrent will send
}

// callError is a fault as the generated client's refusal: its code and words, and the name a caller tells it apart by.
func callError(method string, f *Fault) *client.CallError {
	ce := &client.CallError{Method: method, Code: f.Code, Message: f.Message, Reason: f.Message, ErrName: faultNames[f.Code]}
	// rTorrent's internal error is every refusal of its own, told apart only by its words
	switch {
	case strings.Contains(f.Message, "not found"), strings.Contains(f.Message, "could not find element"):
		ce.ErrName = "ENOENT"
	case strings.HasPrefix(f.Message, "invalid parameters"), strings.Contains(f.Message, "wrong type"):
		ce.ErrName = "EINVAL"
	case strings.Contains(f.Message, "not allowed for untrusted connections"):
		ce.ErrName = "EACCES"
	}

	return ce
}

// overHTTP sends each call as a POST to the web server in front of rTorrent.
func overHTTP(address string, opts Options) func(ctx context.Context, body []byte, read func(io.Reader)) error {
	hc := httpc.New(httpc.Options{Name: "rTorrent", Log: opts.Log, TLS: opts.TLS, HeaderWait: opts.Timeout})
	username, password := opts.Username, opts.Password

	return func(ctx context.Context, body []byte, read func(io.Reader)) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "text/xml")
		if username != "" || password != "" {
			req.SetBasicAuth(username, password)
		}

		//nolint:bodyclose // FetchInto hands the response back closed
		_, err = hc.FetchInto(req, MaxAnswer, func(resp *http.Response, got io.Reader) error {
			// what is not rTorrent's answer is read only as far as saying what it is
			switch resp.StatusCode {
			case http.StatusOK:
			case http.StatusUnauthorized:
				return &httpc.StatusError{Method: http.MethodPost, Path: req.URL.Path, StatusCode: resp.StatusCode, Tries: httpc.Tries(resp), Note: "the login was refused: check the username and password"}
			default:
				head, _ := io.ReadAll(io.LimitReader(got, 4<<10))

				return &httpc.StatusError{Method: http.MethodPost, Path: req.URL.Path, StatusCode: resp.StatusCode, Expected: []int{http.StatusOK}, Body: httpc.Preview(head), Tries: httpc.Tries(resp)}
			}
			br := bufio.NewReaderSize(got, 32<<10)
			if head, _ := br.Peek(512); httpc.IsWebPage(resp.Header.Get("Content-Type"), head) {
				return errors.New("the address answers a web page, not rTorrent: it should end in the path rTorrent is served at, often /RPC2")
			}
			read(br)

			return nil
		})

		return httpc.RedactError(err)
	}
}
