package rtorrentrpc

// scgi.go sends a call to rTorrent's own port or socket, as SCGI: a netstring of headers, then the call. rTorrent answers with lines of
// headers as HTTP writes them, a blank line, the answer, and then hangs up.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/katbyte/go-kt/httpc"
)

// overSCGI sends each call over a connection of its own to the port or socket rTorrent listens on.
func overSCGI(network, address string, opts Options) func(ctx context.Context, body []byte, read func(io.Reader)) error {
	untrusted, log := opts.Untrusted, opts.Log

	return func(ctx context.Context, body []byte, read func(io.Reader)) error {
		var d net.Dialer
		conn, err := d.DialContext(ctx, network, address)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		if deadline, ok := ctx.Deadline(); ok {
			if err := conn.SetDeadline(deadline); err != nil {
				return err
			}
		}
		// a call that is given up on closes the connection, which ends the read below
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()

		if log != nil {
			log.Tracef("rTorrent SCGI call to %s:\n%s", address, traced(body, int64(len(body))))
		}
		if _, err := conn.Write(scgiRequest(body, untrusted)); err != nil {
			return err
		}

		started, got := time.Now(), &heard{r: conn}
		err = scgiAnswer(got, read)
		if log != nil {
			log.Tracef("rTorrent SCGI answer from %s, %d bytes in %s:\n%s", address, got.n, time.Since(started).Round(time.Millisecond), traced(got.head, got.n))
		}
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		return err
	}
}

// heard is what came over a connection: how much, and the start of it, for a trace to show.
type heard struct {
	r    io.Reader
	n    int64
	head []byte
}

func (h *heard) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	h.n += int64(n)
	if room := httpc.DefaultTraceBody - len(h.head); room > 0 {
		h.head = append(h.head, p[:min(n, room)]...)
	}

	return n, err
}

// traced is the start of what was sent or heard, of total bytes, as a trace shows it: cut short where it is long, as a trace over HTTP is.
func traced(head []byte, total int64) string {
	head = head[:min(len(head), httpc.DefaultTraceBody)]
	text := string(bytes.ToValidUTF8(head, []byte("?")))
	if more := total - int64(len(head)); more > 0 {
		text += fmt.Sprintf("\n(%d bytes more, not shown)", more)
	}

	return text
}

// scgiRequest is a call as SCGI frames it: CONTENT_LENGTH first, as SCGI asks, then SCGI's own mark, and rTorrent's mark for a caller it
// does not trust where asked.
func scgiRequest(body []byte, untrusted bool) []byte {
	var headers bytes.Buffer
	for _, kv := range [][2]string{{"CONTENT_LENGTH", strconv.Itoa(len(body))}, {"SCGI", "1"}, {"CONTENT_TYPE", "text/xml"}} {
		headers.WriteString(kv[0] + "\x00" + kv[1] + "\x00")
	}
	if untrusted {
		headers.WriteString("UNTRUSTED_CONNECTION\x001\x00")
	}

	var out bytes.Buffer
	out.WriteString(strconv.Itoa(headers.Len()) + ":")
	out.Write(headers.Bytes())
	out.WriteByte(',')
	out.Write(body)

	return out.Bytes()
}

// maxHeaders is the most of the headers before an answer that are read, which rTorrent keeps to three short lines.
const maxHeaders = 64 << 10

// scgiAnswer reads rTorrent's answer: its headers, which say whether the call was taken, then hands the answer itself to read as it arrives, up
// to MaxAnswer. What read leaves is read too, so that a length the headers give can be held to.
func scgiAnswer(r io.Reader, read func(io.Reader)) error {
	br := bufio.NewReaderSize(io.LimitReader(r, maxHeaders+MaxAnswer+1), 32<<10)
	tp := textproto.NewReader(br)
	headers, err := tp.ReadMIMEHeader()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("rTorrent hung up without answering: is this its SCGI port, and does it take calls from here?")
		}

		return fmt.Errorf("rTorrent's answer has no headers that read: %w", err)
	}
	if status := headers.Get("Status"); status != "" && !strings.HasPrefix(status, "200") {
		return fmt.Errorf("rTorrent answered %s", status)
	}

	body := &countedBody{r: io.LimitReader(br, MaxAnswer+1)}
	read(body)
	if _, err := io.Copy(io.Discard, body); err != nil {
		body.failed = cmp.Or(body.failed, err)
	}

	switch n := headers.Get("Content-Length"); {
	case body.failed != nil:
		return fmt.Errorf("rTorrent's answer was cut off: %w", body.failed)
	case body.n > MaxAnswer:
		return fmt.Errorf("rTorrent's answer is larger than %d MB", MaxAnswer>>20)
	case n != "":
		if want, err := strconv.ParseInt(n, 10, 64); err == nil && want != body.n {
			return fmt.Errorf("rTorrent's answer was cut off: %d bytes of %d", body.n, want)
		}
	}

	return nil
}

// countedBody is an answer as it is read: how much of it came, and the connection's failing, which is not the answer's end.
type countedBody struct {
	r      io.Reader
	n      int64
	failed error
}

func (c *countedBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		c.failed = cmp.Or(c.failed, err)
	}

	return n, err
}
