//go:build acceptance

// Package tools_test runs every MCP tool against a real rTorrent: the throwaway one .scripts/testenv.sh starts in Docker, with the made-up downloads
// lib/testenv loads in it. The run fails when a registered tool was never seen to answer, and when a tool says the login's password.
//
//	make testacc-tools                        # an rTorrent started, tested and torn down
//
//	eval "$(.scripts/testenv.sh up)"           # or drive it by hand
//	go test -tags acceptance ./acceptance/tools/...
//	.scripts/testenv.sh down
package tools_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	// env is the rTorrent under test, and downloads the made-up downloads in it
	env       *testenv.Env
	downloads *testenv.Downloads
	// suite is the one client session every test calls the tools through, with every tool registered, and the record of what was called; rpc is
	// its connection, for what a test sets up or clears away without a tool
	suite *acctest.Suite
	rpc   *rtorrentrpc.Conn
)

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }

// runSuite finds the rTorrent under test, loads the made-up downloads, runs the tests and holds the run to having called every tool and shown no
// password, returning the code to exit with.
func runSuite(m *testing.M) int {
	var err error
	if env, err = testenv.FromEnv(); err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := env.Client()
	if err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	if downloads, err = env.Furnish(ctx, c); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}

	if rpc, err = env.Connect(rtorrentrpc.Options{}); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	if suite, err = served(context.Background(), rpc, everything()); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	suite.Secret(env.Password)
	binary.Secrets = []string{env.Password}

	code := m.Run()
	binary.Remove()

	// every registered tool must have answered something above, not only refused it. Only a whole run can say that, so a -run or -skip filter skips
	// the check
	if acctest.WholeRun() {
		report, err := suite.CoverageReport()
		if err != nil {
			fmt.Fprintln(os.Stderr, "\n"+err.Error())
			code = 1
		}
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			code = 1
		}
	}
	if report := suite.LeakReport(); report != "" {
		fmt.Fprint(os.Stderr, report)
		code = 1
	}
	if err := env.Save(); err != nil {
		fmt.Fprintln(os.Stderr, "noting what the commands answered:", err)
		code = 1
	}

	return code
}

// served is a client session to an MCP server registering the tools the options ask for over a connection.
func served(ctx context.Context, conn *rtorrentrpc.Conn, opts tools.Options) (*acctest.Suite, error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "rtorrent-mcp-acceptance", Version: "test"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	if _, err := tools.RegisterAll(srv, conn, opts); err != nil {
		return nil, err
	}

	return acctest.Connect(ctx, srv)
}

// toolsOptions are the options a second session registers every tool that reads with, and everything every tool.
func toolsOptions() tools.Options {
	return tools.Options{Toolsets: []string{registry.All}}
}

func everything() tools.Options {
	return tools.Options{Toolsets: []string{registry.All}, EnableWrite: true, EnableDelete: true}
}
