package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/rtorrent-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

const (
	testBearer = "s3cret"
	testListen = ":8080"
	coreTool   = "server_info"
)

// Serving itself is go-kt's, tested there. What is this tool's own is what it hands over: the flags, and the names an operator and a client are told.
func TestServeHandsOverTheFlagsAndThisToolsOwnNames(t *testing.T) {
	t.Parallel()

	if got, want := serving(t, "--listen", testListen, "--auth-token", testBearer, "--allow-no-auth"), (server.Options{Listen: testListen, AuthToken: testBearer, AllowNoAuth: true, Name: "rtorrent-mcp", EnvPrefix: "RTORRENT"}); got != want {
		t.Errorf("how it serves = %+v, want %+v", got, want)
	}
}

// serving is how the tool would serve, given a command line.
func serving(t *testing.T, args ...string) server.Options {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	if err := root.ParseFlags(args); err != nil {
		t.Fatal(err)
	}

	return f.Serve
}

// The health probe has to stay outside the auth check, or a container with a token configured never becomes healthy; the MCP endpoint is behind it,
// and a client sent away is told whose token it lacks.
func TestTheHealthProbeIsOpenAndTheEndpointIsBehindTheToken(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: toolName, Version: "test"}, nil)
	routes := server.Handler(srv, serving(t, "--auth-token", testBearer))

	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, server.HealthPath, http.NoBody))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Errorf("%s with a token configured = %d %q, want 200 ok", server.HealthPath, rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, server.Path, strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("%s without a token = %d, want 401", server.Path, rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") || !strings.Contains(got, "rtorrent-mcp") {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge naming rtorrent-mcp", got)
	}
}

// --listen with no bearer token is an open port, so serve refuses it unless the operator said so in as many words, and the refusal names this tool's
// own variables. It is refused before rTorrent is asked anything.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestServeRefusesAnOpenPortAndAContradiction(t *testing.T) {
	if _, err := run(t, "serve", "--server", testServer, "--listen", "127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "RTORRENT_AUTH_TOKEN") || !strings.Contains(err.Error(), "RTORRENT_ALLOW_NO_AUTH") {
		t.Errorf("--listen with no token = %v, want a refusal naming both ways out", err)
	}
	// --read-only was a setting once: every tool only reads unless told otherwise, so it said nothing, and is gone
	if _, err := run(t, "serve", "--server", testServer, "--read-only"); err == nil || !strings.Contains(err.Error(), "unknown flag: --read-only") {
		t.Errorf("--read-only = %v", err)
	}
	if _, err := run(t, "serve", "--server", testServer, "--enable-delete"); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("--enable-delete alone = %v", err)
	}
	if _, err := run(t, "serve", "--server", testServer, "--ask"); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("--ask alone = %v", err)
	}
	if _, err := run(t, "serve", "--server", "ftp://seedbox.example.net"); err == nil || !strings.Contains(err.Error(), "is not http://") {
		t.Errorf("serve with an address that is not rTorrent's = %v", err)
	}
	if _, err := run(t, "serve"); err == nil || !strings.Contains(err.Error(), "server") {
		t.Errorf("serve with no server = %v", err)
	}
}

// `rtorrent-mcp tools` needs no rTorrent, so it has to work with nothing configured: it lists the default toolsets, which only read.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsListsWhatWouldBeRegisteredWithNothingConfigured(t *testing.T) {
	out, err := run(t, "tools")
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	core, audit := tools.Toolsets["core"], tools.Toolsets["audit"]
	n := len(core) + len(audit)
	for _, want := range append(append([]string{fmt.Sprintf("core (%d)", len(core)), fmt.Sprintf("audit (%d)", len(audit)), fmt.Sprintf("%d tools: %d read, 0 write, 0 delete", n, n)}, core...), audit...) {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	for _, want := range []string{"toolsets: all, audit, automation, commands, core, downloads, settings, trackers", "families: audit, command, download,", "Default is core,audit", "--toolsets all", "only tools that read are listed; --enable-write registers the ones that change something", "RTORRENT_TOOLSETS"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
	// one line a tool: its name, its kind and its first sentence
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, coreTool) && (!strings.Contains(line, " read ") || strings.Count(line, ". ") > 0) {
			t.Errorf("the line for %s is not its name, kind and one sentence: %q", coreTool, line)
		}
	}
}

// What the listing holds and what it says is held back follow the flags, and a choice that cannot be made is refused as serve refuses it.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsFollowsTheFlags(t *testing.T) {
	if out, err := run(t, "tools", "--allow-tools", "server_i*", "-q"); err != nil || strings.TrimSpace(out) != coreTool {
		t.Errorf("tools --allow-tools server_i* -q = %q, %v", out, err)
	}
	if out, err := run(t, "tools", "--toolsets", "core", "--deny-tools", "*_get,file_*", "-q"); err != nil || strings.Join(strings.Fields(out), " ") != "download_list label_list server_info" {
		t.Errorf("tools --toolsets core --deny-tools *_get,file_* -q = %q, %v", out, err)
	}

	out, err := run(t, "tools", "--toolsets", "all", "--enable-write")
	if err != nil || !strings.Contains(out, "delete tools are hidden; --enable-delete registers them") || strings.Contains(out, "only tools that read") {
		t.Errorf("with --enable-write: %v\n%s", err, out)
	}
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--enable-delete")
	if err != nil || strings.Contains(out, "tools are hidden") || strings.Contains(out, "only tools that read") || strings.Contains(out, "asks") {
		t.Errorf("with everything enabled the listing still says something is held back: %v\n%s", err, out)
	}

	// --ask marks what the other flags list that changes or deletes as asking first, and lists nothing more
	out, err = run(t, "tools", "--toolsets", "trackers", "--enable-write", "--ask")
	if err != nil || !strings.Contains(out, "tracker_add                      write, asks ") || !strings.Contains(out, "download_list                    read         ") || !strings.Contains(out, "6 of them ask the person at the client before each call") {
		t.Errorf("with --enable-write --ask: %v\n%s", err, out)
	}
	out, err = run(t, "tools", "--toolsets", "downloads", "--enable-write", "--enable-delete", "--ask")
	if err != nil || !strings.Contains(out, "download_remove                  delete, asks ") || !strings.Contains(out, "11 of them ask the person at the client before each call") {
		t.Errorf("with --enable-write --enable-delete --ask: %v\n%s", err, out)
	}

	if _, err = run(t, "tools", "--enable-delete"); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("tools --enable-delete alone = %v", err)
	}
	if _, err = run(t, "tools", "--toolsets", "nope"); err == nil || !strings.Contains(err.Error(), "core") {
		t.Errorf("an unknown toolset = %v, want an error naming the sets", err)
	}
}
