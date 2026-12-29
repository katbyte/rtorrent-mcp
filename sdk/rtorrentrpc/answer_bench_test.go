package rtorrentrpc_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// bigList is what rTorrent answers download_list's d.multicall2 for many downloads: a row of 23 answers each, as a large seedbox holds.
func bigList(downloads int) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><methodResponse><params><param><value><array><data>`)
	for i := range downloads {
		b.WriteString("<value><array><data>")
		fmt.Fprintf(&b, "<value><string>%040X</string></value><value><string>Some.Linux.Distribution.%d.x86_64.iso</string></value>", i, i)
		for range 10 {
			fmt.Fprintf(&b, "<value><i8>%d</i8></value>", 1<<30+i)
		}
		b.WriteString("<value><string>linux</string></value><value><string>/data/seed/some/long/folder/name</string></value>")
		for range 3 {
			b.WriteString("<value><i8>1</i8></value>")
		}
		b.WriteString("<value><string></string></value>")
		for range 4 {
			b.WriteString("<value><i8>1797993946</i8></value>")
		}
		b.WriteString("</data></array></value>")
	}
	b.WriteString("</data></array></value></param></params></methodResponse>")

	return []byte(b.String())
}

// answering is an address that answers every call with body: the web server in front of rTorrent, or its SCGI port.
func answering(b *testing.B, over string, body []byte) string {
	b.Helper()

	if over == "http" {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write(body)
		}))
		b.Cleanup(srv.Close)

		return srv.URL + "/RPC2"
	}

	l, err := (&net.ListenConfig{}).Listen(b.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = l.Close() })
	head := fmt.Appendf(nil, "Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: %d\r\n\r\n", len(body))
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				// the request is read up to its body, which ends it, and then answered
				buf := make([]byte, 64<<10)
				_, _ = c.Read(buf)
				_, _ = c.Write(head)
				_, _ = c.Write(body)
			}()
		}
	}()

	return "scgi://" + l.Addr().String()
}

// peakHeap samples how much the heap holds while a benchmark runs, for the most it held beyond what it held before.
type peakHeap struct {
	base, peak atomic.Uint64
	stop       chan struct{}
	done       sync.WaitGroup
}

func heldNow() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)

	return s[0].Value.Uint64()
}

func watchHeap() *peakHeap {
	runtime.GC() //nolint:revive // the heap is measured from a clean start
	p := &peakHeap{stop: make(chan struct{})}
	p.base.Store(heldNow())
	p.done.Go(func() {
		tick := time.NewTicker(100 * time.Microsecond)
		defer tick.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-tick.C:
				if now := heldNow(); now > p.peak.Load() {
					p.peak.Store(now)
				}
			}
		}
	})

	return p
}

func (p *peakHeap) report(b *testing.B) {
	b.Helper()

	close(p.stop)
	p.done.Wait()
	b.ReportMetric(float64(p.peak.Load()-min(p.base.Load(), p.peak.Load()))/(1<<20), "peak-MB")
}

// A list of 5,000 downloads, read over each way to rTorrent into the rows a tool reads: what it costs in memory held at once, memory taken in all,
// and time.
func BenchmarkAListOfManyDownloadsIsRead(b *testing.B) {
	body := bigList(5000)
	for _, over := range []string{"http", "scgi"} {
		b.Run(over, func(b *testing.B) {
			conn, err := rtorrentrpc.Dial(answering(b, over, body), rtorrentrpc.Options{})
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()

			heap := watchHeap()
			for b.Loop() {
				var rows [][]any
				if err := conn.Call(b.Context(), "d.multicall2", []any{"", "main"}, &rows); err != nil || len(rows) != 5000 {
					b.Fatalf("%d rows, %v", len(rows), err)
				}
			}
			heap.report(b)
		})
	}
}
