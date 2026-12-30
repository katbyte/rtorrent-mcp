//go:build acceptance

// The binary, not the package. Everything else in this suite drives tools.RegisterAll in process, which is every line of tool code the binary runs;
// what it never touches is the thin layer around it: stdio framing, the flags and environment reaching the server, the HTTP routes, and what a bad
// start says. Those break silently: a stray line on stdout corrupts the protocol and a client simply fails to connect, with every other test green.
//
// So this is a smoke test: the real binary, built from this checkout, spoken to the way a client speaks to it, against the same rTorrent.
package tools_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// binary is rtorrent-mcp built from this checkout, once for the run.
var binary = &acctest.Binary{Root: "../..", Name: "rtorrent-mcp", CoverPkg: "./tools/...,./cli/...,./sdk/..."}

// serverEnv is the environment a client would give the binary: the rTorrent under test, through the web server in front of it, and its login.
func serverEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return acctest.BareEnv(t, append([]string{"RTORRENT_SERVER=" + env.Server, "RTORRENT_USERNAME=" + env.User, "RTORRENT_PASSWORD=" + env.Password}, extra...)...)
}

// stdio starts "rtorrent-mcp serve" as a client does, in an empty folder, connects an MCP session over its stdin and stdout, and keeps everything
// the process wrote to each stream so a test can read them.
func stdio(t *testing.T, environ []string, args ...string) (session *mcp.ClientSession, wrote, wroteErr *acctest.Output) {
	t.Helper()

	return binary.Stdio(t, "", environ, append([]string{"serve"}, args...)...)
}

// said is the text of a tool's answer.
func said(res *mcp.CallToolResult) string {
	var text strings.Builder
	for _, content := range res.Content {
		if piece, isText := content.(*mcp.TextContent); isText {
			text.WriteString(piece.Text)
		}
	}

	return text.String()
}

// reachedThrough says whether server_info through a session answers for the rTorrent under test, which proves the address and the login reached
// the connection the binary made.
func reachedThrough(t *testing.T, session *mcp.ClientSession) bool {
	t.Helper()

	info, err := acctest.Over(t.Context(), session).Invoke("server_info", nil)
	if err != nil {
		t.Fatalf("through the binary: %v", err)
	}

	return strings.HasPrefix(acctest.Str(info["version"]), "0.16.") && acctest.NumOr0(info["downloads"]) >= 5
}

// MCP over stdio uses stdout for the protocol: one line of anything else - a print, a log line, a cobra message - corrupts the stream, and the client
// fails to connect with every test still green. So the binary is run at the most verbose log level and every line it writes to stdout is checked.
func TestTheBinarySpeaksOnlyTheProtocolOnStdout(t *testing.T) {
	session, out, errOut := stdio(t, serverEnv(t, "RTORRENT_LOG=TRACE"), "--toolsets", "all")

	if !reachedThrough(t, session) {
		t.Error("server_info through the binary does not answer for the rTorrent under test")
	}
	if err := session.Close(); err != nil {
		t.Errorf("closing the session: %v", err)
	}

	for i, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var msg struct {
			JSONRPC string `json:"jsonrpc"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Fatalf("stdout line %d is not a protocol message, which breaks the stream: %q", i+1, line)
		}
	}
	// the logging that must not be on stdout does happen, on stderr: the version it started as first, the start, and the traffic at trace, with no
	// password in it
	logged := errOut.String()
	if !strings.Contains(logged, "registered") || !strings.Contains(logged, "POST /RPC2") {
		t.Errorf("stderr has no start line and no traffic at trace level: %q", logged)
	}
	if first, _, _ := strings.Cut(logged, "\n"); !strings.Contains(first, `msg="rtorrent-mcp `) || !strings.HasSuffix(first, ` starting"`) {
		t.Errorf("stderr does not open with the version the binary started as: %q", first)
	}
}

// The traffic over rTorrent's own SCGI port is traced as that over HTTP is, on stderr.
func TestTheBinaryTracesWhatItSendsOverSCGI(t *testing.T) {
	session, _, errOut := stdio(t, acctest.BareEnv(t, "RTORRENT_SERVER="+env.SCGI), "--log", "trace")
	if !reachedThrough(t, session) {
		t.Error("server_info through the binary does not answer over SCGI")
	}
	if err := session.Close(); err != nil {
		t.Errorf("closing the session: %v", err)
	}

	if logged := errOut.String(); !strings.Contains(logged, "rTorrent SCGI call to") || !strings.Contains(logged, "rTorrent SCGI answer from") || !strings.Contains(logged, "Status: 200 OK") {
		t.Errorf("stderr has no SCGI traffic at trace level: %q", logged)
	}
}

// The flags and the environment have to reach the running server, not just parse: what a client lists is what was asked for.
func TestTheBinaryRegistersWhatTheFlagsAsk(t *testing.T) {
	core := []string{"download_get", "download_list", "file_list", "label_list", "server_info"}
	audits := []string{"audit_all", "audit_downloads", "audit_duplicates", "audit_orphans", "audit_paths", "audit_seeding", "audit_settings", "audit_space", "audit_trackers"}
	for _, c := range []struct {
		name string
		env  []string
		args []string
		want []string
	}{
		{name: "the default sets are core and the audits", want: append(slices.Clone(audits), core...)},
		{name: "a family from the environment, with core beside it", env: []string{"RTORRENT_TOOLSETS=view"}, want: append([]string{"view_list"}, core...)},
		{name: "--allow-tools alone is only the tools it names", args: []string{"--allow-tools", "server_i*"}, want: []string{"server_info"}},
		{name: "--deny-tools takes away", args: []string{"--toolsets", "all", "--deny-tools", "*_list,*_get,*_info,command_*"}, want: audits},
		{name: "--deny-tools from the environment", env: []string{"RTORRENT_DENY_TOOLS=*_get,audit_*"}, want: []string{"download_list", "file_list", "label_list", "server_info"}},
		{name: "writes and deletes when asked", args: []string{"--allow-tools", "download_remove,tracker_*", "--enable-write", "--enable-delete"}, want: []string{"download_remove", "tracker_add", "tracker_announce", "tracker_edit", "tracker_list"}},
		{name: "the same, each asking first", args: []string{"--allow-tools", "download_remove,tracker_*", "--enable-write", "--enable-delete", "--ask"}, want: []string{"download_remove", "tracker_add", "tracker_announce", "tracker_edit", "tracker_list"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// an empty working directory: only the flags and the environment under test decide what is registered
			session, _, _ := stdio(t, serverEnv(t, c.env...), c.args...)
			slices.Sort(c.want)
			if listed := acctest.ToolNamesOf(t, session); !slices.Equal(listed, c.want) {
				t.Errorf("registered %v, want %v", listed, c.want)
			}
		})
	}
}

// Each way to rTorrent the flags name reaches it: the web server in front with its login, and rTorrent's own SCGI port. A caller rTorrent does not
// trust is told what it will not say, and not refused.
func TestTheBinaryReachesRTorrentEachWay(t *testing.T) {
	for name, environ := range map[string][]string{
		"the web server in front, with its login": serverEnv(t),
		"its SCGI port": acctest.BareEnv(t, "RTORRENT_SERVER="+env.SCGI),
	} {
		t.Run(name, func(t *testing.T) {
			if session, _, errOut := stdio(t, environ); !reachedThrough(t, session) {
				t.Errorf("server_info does not answer for the rTorrent under test\n%s", errOut)
			}
		})
	}

	session, _, _ := stdio(t, acctest.BareEnv(t, "RTORRENT_SERVER="+env.SCGI, "RTORRENT_UNTRUSTED=true"))
	info, err := acctest.Over(t.Context(), session).Invoke("server_info", nil)
	if err != nil || !strings.HasPrefix(acctest.Str(info["version"]), "0.16.") || strings.Contains(acctest.Str(info["note"]), "does not trust") != distrusts(t) {
		t.Errorf("server_info as a caller rTorrent does not trust = %v, %v", info, err)
	}
}

// The settings file is the one in the home folder, or the one --config names. One in the folder the binary is started in is not read. A setting of
// two words is spelled there as the environment spells it.
func TestTheBinaryReadsItsSettingsFile(t *testing.T) {
	dir := t.TempDir()
	named := filepath.Join(dir, "settings")
	if err := os.WriteFile(named, []byte("SERVER="+env.Server+"\nUSERNAME="+env.User+"\nRTORRENT_PASSWORD="+env.Password+"\nTOOLSETS=view\nLOG=debug\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// nothing in the environment: the file is all it has
	session, _, errOut := stdio(t, acctest.BareEnv(t), "--config", named)
	if listed := acctest.ToolNamesOf(t, session); !slices.Contains(listed, "view_list") || len(listed) != 6 {
		t.Errorf("the toolset in the settings file was not used: %v", listed)
	}
	if !reachedThrough(t, session) {
		t.Error("the address and the login in the settings file did not reach the connection")
	}
	if logged := errOut.String(); !strings.Contains(logged, "level=debug") {
		t.Errorf("the level in the settings file was not used: %q", logged)
	}

	// the same file as the home folder's
	home := t.TempDir()
	if err := os.Rename(named, filepath.Join(home, ".rtorrent-mcp")); err != nil {
		t.Fatal(err)
	}
	if out, _, err := binary.Run(t, "", []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}, "info"); err != nil || !strings.HasPrefix(out, "rTorrent 0.16.") {
		t.Errorf("info with only the home folder's settings file wrote %q and ended %v", out, err)
	}

	// and as one in the folder started in, which is left alone
	if _, stderr, err := binary.Run(t, home, acctest.BareEnv(t), "info"); err == nil || !strings.Contains(stderr, "server parameter can't be empty") {
		t.Errorf("info started beside a settings file, with none in home, ended %v having written %q; want it to have no rTorrent", err, stderr)
	}
}

// --listen has to serve the protocol at /mcp behind the bearer check, answer the health probe a container watches, stay up, and shut down when asked.
func TestTheBinaryServesHTTP(t *testing.T) {
	const token = "zzyzx-binary-token" //nolint:gosec // G101: a made-up value for the throwaway server, which is no credential of anything real

	ctx := context.WithoutCancel(t.Context())
	base, errOut, stop := binary.HTTP(t, "", serverEnv(t), "serve", "--auth-token", token, "--toolsets", "all")

	// get answers the status and the challenge, if any
	get := func(path, auth string) (status int, challenge string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Fatal(err)
		}

		return res.StatusCode, res.Header.Get("WWW-Authenticate")
	}

	t.Run("the endpoint is behind the bearer check", func(t *testing.T) {
		if status, challenge := get("/mcp", ""); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with no token = %d, want 401", status)
		} else if !strings.Contains(challenge, "Bearer") {
			t.Errorf("no Bearer challenge: %q", challenge)
		}
		if status, _ := get("/mcp", "Bearer nope"); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with the wrong token = %d, want 401", status)
		}
		// rTorrent's password is not the token this endpoint takes
		if status, _ := get("/mcp", "Bearer "+env.Password); status != http.StatusUnauthorized {
			t.Errorf("GET /mcp with rTorrent's password = %d, want 401", status)
		}
		if status, _ := get("/nope", "Bearer "+token); status != http.StatusNotFound {
			t.Errorf("GET /nope = %d, want 404", status)
		}
	})

	// the session stays open through the shutdown below, as a client that is still connected when the container is stopped would
	var session *mcp.ClientSession
	t.Run("and serves the protocol with it", func(t *testing.T) {
		var err error
		session, err = mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: acctest.Bearer(token)}}, nil)
		if err != nil {
			t.Fatalf("connecting over HTTP: %v\n%s", err, errOut)
		}
		t.Cleanup(func() { _ = session.Close() })

		if !reachedThrough(t, session) { //nolint:contextcheck // the helper asks with the test's own context, which outlives this one's deadline for starting the binary
			t.Error("server_info over HTTP does not answer for the rTorrent under test")
		}
	})

	t.Run("and shuts down when asked, with a client still connected", func(t *testing.T) {
		if session == nil {
			t.Skip("no session to hold open")
		}
		// a container gets ten seconds to stop before it is killed
		if err := stop(5 * time.Second); err != nil {
			t.Errorf("asked to stop with a client connected: %v\n%s", err, errOut)
		}
	})
}

// A start that cannot work has to say so and stop. A client waiting on stdio sees nothing at all otherwise, and a container restarts in a loop.
func TestTheBinaryRefusesAStartItCannotMake(t *testing.T) {
	wrong := filepath.Join(t.TempDir(), "settings")
	if err := os.WriteFile(wrong, []byte("SERVER="+env.Server+"\nREAD_ONLY=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		env  []string
		args []string
		says string
	}{
		{name: "no server", env: acctest.BareEnv(t), says: "server parameter can't be empty"},
		{name: "an address that is not rTorrent's", env: acctest.BareEnv(t, "RTORRENT_SERVER=ftp://seedbox.example.net"), says: "is not http://"},
		{name: "a password file that is not there", env: acctest.BareEnv(t, "RTORRENT_SERVER="+env.Server, "RTORRENT_PASSWORD_FILE=/nowhere/zzyzx"), says: "/nowhere/zzyzx"},
		{name: "--listen with no auth token", args: []string{"--listen", "127.0.0.1:0"}, says: "RTORRENT_AUTH_TOKEN"},
		{name: "a toolset that does not exist", args: []string{"--toolsets", "zzyzx"}, says: "zzyzx"},
		{name: "an allow pattern matching nothing", args: []string{"--allow-tools", "zzyzx_*"}, says: "zzyzx_*"},
		{name: "deleting with no leave to change", args: []string{"--enable-delete"}, says: "--enable-delete needs --enable-write"},
		{name: "asking with nothing to ask about", args: []string{"--ask"}, says: "--ask needs --enable-write"},
		{name: "a setting long gone", args: []string{"--read-only"}, says: "unknown flag: --read-only"},
		{name: "a settings file naming what is no setting", args: []string{"--config", wrong}, says: "READ_ONLY in " + wrong + " names no setting"},
		{name: "a settings file that is not there", args: []string{"--config", "/nowhere/zzyzx"}, says: "/nowhere/zzyzx"},
		{name: "a flag there is none of", args: []string{"--zzyzx"}, says: "zzyzx"},
	} {
		t.Run(c.name, func(t *testing.T) {
			environ := c.env
			if environ == nil {
				environ = serverEnv(t)
			}
			out, stderr, err := binary.Run(t, "", environ, append([]string{"serve"}, c.args...)...)
			if err == nil || !strings.Contains(stderr, c.says) {
				t.Errorf("ended %v having written %q to stderr, want a refusal saying %q", err, stderr, c.says)
			}
			if out != "" {
				t.Errorf("a refused start wrote to stdout, which carries the protocol: %q", out)
			}
		})
	}
}

// rTorrent is asked nothing at start, so a password that is wrong is not a start the binary refuses: it is what the first tool says, in words a
// person can act on and with no password in them.
func TestTheBinarySaysTheLoginIsWrongWhenAToolIsCalled(t *testing.T) {
	const wrong = "zzyzx-not-the-password"

	session, out, errOut := stdio(t, acctest.BareEnv(t, "RTORRENT_SERVER="+env.Server, "RTORRENT_USERNAME="+env.User, "RTORRENT_PASSWORD="+wrong))
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "server_info"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("server_info with a wrong password answered %v", res.StructuredContent)
	}
	if text := said(res); !strings.Contains(text, "the login was refused") {
		t.Errorf("with a wrong password the binary says %q", text)
	}
	if strings.Contains(said(res)+out.String()+errOut.String(), wrong) {
		t.Error("the password that was refused is repeated in what the binary wrote")
	}
}

// With --ask, a client that cannot ask its user is refused each change, and rTorrent never sees it.
func TestTheBinaryRefusesAChangeItCannotAskAbout(t *testing.T) {
	hash, _ := added(t, testenv.TorrentOf{Name: "never-asked", Size: 16 << 10}, map[string]any{"start": false})

	session, _, _ := stdio(t, serverEnv(t), "--enable-write", "--ask", "--allow-tools", "download_*")
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "download_edit", Arguments: map[string]any{"hashes": []string{hash}, "label": "never-asked"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(said(res), "cannot ask its user") {
		t.Fatalf("a change with no way to ask = %q", said(res))
	}
	if got := suite.Call(t, "download_get", map[string]any{"hash": hash}); got["label"] != "" {
		t.Errorf("the download after = %v", got)
	}
}

// Over HTTP, with --ask, a client that can ask its user puts each change to them: a no leaves rTorrent as it was, and a yes makes the change and then
// the removal.
func TestTheBinaryAsksOverHTTP(t *testing.T) {
	const token = "zzyzx-asking-token" //nolint:gosec // G101: a made-up value for the throwaway server, which is no credential of anything real
	ctx := context.WithoutCancel(t.Context())
	hash, _ := added(t, testenv.TorrentOf{Name: "asked-over-http", Size: 16 << 10}, map[string]any{"start": false})

	base, errOut, _ := binary.HTTP(t, "", serverEnv(t), "serve", "--auth-token", token, "--enable-write", "--enable-delete", "--ask", "--allow-tools", "download_*")

	// the user answers what say holds, and every question is kept
	var mu sync.Mutex
	say, asked := "decline", []string{}
	answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		mu.Lock()
		defer mu.Unlock()

		asked = append(asked, req.Params.Message)

		return &mcp.ElicitResult{Action: say}, nil
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: answer}).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: acctest.Bearer(token)}}, nil)
	if err != nil {
		t.Fatalf("connecting over HTTP: %v\n%s", err, errOut)
	}
	t.Cleanup(func() { _ = session.Close() })

	call := func(name string, args map[string]any) (text string, failed bool) {
		t.Helper()

		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		return said(res), res.IsError
	}
	label := func() any { return suite.Call(t, "download_get", map[string]any{"hash": hash})["label"] }
	edit := map[string]any{"hashes": []string{hash}, "label": "asked"}

	if text, failed := call("download_edit", edit); !failed || !strings.Contains(text, "did not say yes") || label() != "" {
		t.Fatalf("a change said no to = %q", text)
	}

	mu.Lock()
	say = "accept"
	mu.Unlock()
	if text, failed := call("download_edit", edit); failed || label() != "asked" {
		t.Fatalf("a change said yes to = %q", text)
	}
	if text, failed := call("download_remove", map[string]any{"hashes": []string{hash}, "confirm": true}); failed || suite.CallErr(t, "download_get", map[string]any{"hash": hash}) == "" {
		t.Errorf("a removal said yes to = %q", text)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 3 || !strings.Contains(asked[2], "download_remove") || !strings.Contains(asked[2], hash) || !strings.Contains(asked[2], "Its data stays where it is.") {
		t.Errorf("asked %q", asked)
	}
}

// The commands a person runs to check an install, rather than a client.
func TestTheBinarysCommandsForAPerson(t *testing.T) {
	run := func(t *testing.T, args ...string) string {
		t.Helper()

		out, stderr, err := binary.Run(t, "", serverEnv(t), args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stderr)
		}

		return out
	}

	if got := run(t, "version"); !strings.HasPrefix(got, "rtorrent-mcp ") {
		t.Errorf("version = %q", got)
	}
	// tools needs no rTorrent, and says what it would register
	if got := run(t, "tools", "-q", "--toolsets", "all", "--enable-write", "--enable-delete"); len(strings.Fields(got)) != len(suite.ToolNames(t)) {
		t.Errorf("tools -q listed %d tools, and the server registers %d", len(strings.Fields(got)), len(suite.ToolNames(t)))
	}
	if got := run(t, "info"); !strings.HasPrefix(got, "rTorrent 0.16.") || !strings.HasSuffix(got, " at "+env.Server+"\n") {
		t.Errorf("info = %q", got)
	}
}
