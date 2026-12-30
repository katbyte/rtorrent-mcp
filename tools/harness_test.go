package tools

import (
	"context"
	"fmt"
	"os/exec"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools end to end against the stand-in rTorrent: the commands a handler sends and the answer it makes of them, with no rTorrent. The live suite
// under acceptance/tools holds the same tools to a real one.

// everything is the options that register every tool: the ones that change something, and the ones that delete.
var everything = Options{EnableWrite: true, EnableDelete: true}

// session connects an in-memory MCP client to a server registering every tool against the stand-in, over the address given.
func session(t *testing.T, address string, opts Options) *acctest.Suite {
	t.Helper()

	return over(t, address, rtorrentrpc.Options{}, opts)
}

// over is session, with the connection made as rpc says.
func over(t *testing.T, address string, rpc rtorrentrpc.Options, opts Options) *acctest.Suite {
	t.Helper()

	conn, err := rtorrentrpc.Dial(address, rpc)
	if err != nil {
		t.Fatal(err)
	}

	return connectedWith(t, conn, opts)
}

// connected is a session of every tool over a connection a test made.
func connected(t *testing.T, conn *rtorrentrpc.Conn) *acctest.Suite {
	t.Helper()

	return connectedWith(t, conn, everything)
}

// connectedWith is a session registering the tools the options let in over a connection.
func connectedWith(t *testing.T, conn *rtorrentrpc.Conn, opts Options) *acctest.Suite {
	t.Helper()

	m := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	opts.Toolsets = []string{mcpregistry.All}
	if _, err := RegisterAll(m, conn, opts); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	suite, err := acctest.Connect(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = suite.Session.Close() })

	return suite
}

// standIn is a stand-in rTorrent and a session of every tool over HTTP to it.
func standIn(t *testing.T) (*rtorrenttest.Server, *acctest.Suite) {
	t.Helper()

	rt := rtorrenttest.New(t)

	return rt, session(t, rt.URL(), everything)
}

// unreachable is a connection to an rTorrent that is never called, for the tests of which tools are registered: nothing is sent until a call is made.
func unreachable(t *testing.T) *rtorrentrpc.Conn {
	t.Helper()

	conn, err := rtorrentrpc.Dial("scgi://127.0.0.1:1", rtorrentrpc.Options{})
	if err != nil {
		t.Fatal(err)
	}

	return conn
}

// register is the names RegisterAll registers for the options.
func register(t *testing.T, opts Options) []string {
	t.Helper()

	names, err := RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()}), unreachable(t), opts)
	if err != nil {
		t.Fatal(err)
	}

	return names
}

// runsShell has the stand-in run what a tool gives sh for real, on this machine, as rTorrent runs it on its own: a test keeps what the script reads
// in a folder of its own.
func runsShell(t *testing.T, rt *rtorrenttest.Server) {
	t.Helper()

	rt.Handle("execute.capture_nothrow", func(params []any) (any, error) { return ranShell(t, params), nil })
}

// ranShell runs what a tool gave sh, and answers what it printed.
func ranShell(t *testing.T, params []any) string {
	t.Helper()

	args := make([]string, 0, len(params))
	for _, p := range params[1:] {
		args = append(args, fmt.Sprint(p))
	}
	out, _ := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput() //nolint:gosec // G204: the tools' own scripts, on a test's own folder

	return string(out)
}

// ran is how many times the stand-in was sent a command.
func ran(rt *rtorrenttest.Server, method string) int {
	n := 0
	for _, c := range rt.Calls() {
		if c.Method == method {
			n++
		}
	}

	return n
}
