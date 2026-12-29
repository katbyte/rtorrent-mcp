package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/rtorrent-mcp/tools"
	"github.com/spf13/cobra"
)

const (
	testServer   = "https://seedbox.example.net/RPC2"
	testUser     = "seeder"
	testPassword = "6f0e2d4c1a3b4c5d8e9f" //nolint:gosec // a made-up password for the stand-in
	settingsFile = ".rtorrent-mcp"
	caPEM        = "/etc/seedbox-ca.pem"
	allSets      = "all"
	downloadGlob = "download_*"
	getGlob      = "*_get"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home.
// Reading the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, settingsFile, "SERVER=https://from-file\nUSERNAME="+testUser+"\nPASSWORD=from-file\npassword-file=/run/secrets/rtorrent\nRTORRENT_CA_FILE="+caPEM+"\nUNTRUSTED=true\nENABLE_WRITE=true\nTOOLSETS=downloads, trackers\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"RTORRENT_SERVER": "https://from-env", "RTORRENT_FINGERPRINT": "AB:CD", "RTORRENT_SKIP_CERTIFICATE_CHECK": "true", "RTORRENT_AUTH_TOKEN": "from-env", "RTORRENT_ENABLE_DELETE": "true", "RTORRENT_DENY_TOOLS": getGlob}, "--server", testServer, "--allow-tools", downloadGlob)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != testServer || f.Username != testUser || f.Password != "from-file" || f.PasswordFile != "/run/secrets/rtorrent" || f.Fingerprint != "AB:CD" || f.CAFile != caPEM || !f.SkipCertificateCheck || !f.Untrusted {
		t.Errorf("this tool's settings = %+v", f)
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{"downloads", "trackers"}) || !slices.Equal(f.Tools.Allow, []string{downloadGlob}) || !slices.Equal(f.Tools.Deny, []string{getGlob}) {
		t.Errorf("which tools = %+v", f.Tools)
	}
	if f.Serve.Listen != ":1" || f.Serve.AuthToken != "from-env" || f.Serve.AllowNoAuth || f.Serve.Name != "rtorrent-mcp" || f.Serve.EnvPrefix != "RTORRENT" {
		t.Errorf("how it serves = %+v", f.Serve)
	}
}

// With no settings file and nothing in the environment, nothing is set: the tool only reads, over stdio.
func TestNothingIsSetByDefault(t *testing.T) {
	t.Parallel()

	f, err := load(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != "" || f.Password != "" || f.PasswordFile != "" || f.SkipCertificateCheck || f.Untrusted || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("flags = %+v, want nothing set", f)
	}
}

// --config names a settings file to read in place of the one in home, and a name in either that is no setting stops the start. --read-only was
// a setting once: a file that still holds it is told so, and not quietly left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, settingsFile, "SERVER=https://from-home\nPASSWORD=from-home\n")
	named := write(t, elsewhere, "work", "SERVER=https://from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"RTORRENT_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "https://from-named" || f.Password != "" {
			t.Errorf("a file named by %s: server %q, password set %t, %v; want the named file alone", name, f.Server, f.Password != "", err)
		}
	}

	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nPASSWORD=" + testPassword + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, settingsFile, body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), testPassword) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}

	// how much is logged is a setting too, and a word that is no level stops the start
	loud := t.TempDir()
	write(t, loud, settingsFile, "LOG=loud\n")
	if _, err := load(t, loud, nil); err == nil || !strings.Contains(err.Error(), "is not a value --log takes") {
		t.Errorf("a file asking for a level there is none of: %v", err)
	}
}

// Each command that reads a setting reads the settings file, and stops on a name in it that is no setting; version reads none, and still runs.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestEachCommandReadsTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, settingsFile, "TOOLSETS=trackers\n")
	if out, err := runAt(t, home, "tools", "-q"); err != nil || !strings.Contains(out, "tracker_list") {
		t.Errorf("tools beside a settings file naming a toolset = %q, %v", out, err)
	}

	wrong := t.TempDir()
	path := write(t, wrong, settingsFile, "SERVER="+testServer+"\nSERVR=x\n")
	for _, command := range []string{"serve", "info", "tools"} {
		if _, err := runAt(t, wrong, command); err == nil || !strings.Contains(err.Error(), "SERVR in "+path+" names no setting") {
			t.Errorf("%s beside a settings file with a name that is no setting = %v", command, err)
		}
	}
	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, "rtorrent-mcp ") {
		t.Errorf("version beside a settings file that is wrong = %q, %v", out, err)
	}
}

// A session only reads unless it is told otherwise, and with no toolset asked for gets the default sets; an allow list alone is the whole choice.
// Deleting or asking with nothing changed is refused, naming this tool's variable.
func TestToolOptionsReadUntilToldOtherwiseAndRefuseAContradiction(t *testing.T) {
	t.Parallel()

	options := func(args ...string) (tools.Options, error) {
		f, err := load(t, t.TempDir(), nil, args...)
		if err != nil {
			t.Fatalf("load with %v: %v", args, err)
		}

		return f.ToolOptions()
	}

	opts, err := options()
	if err != nil || opts.EnableWrite || opts.EnableDelete || opts.Ask || !slices.Equal(opts.Toolsets, DefaultToolsets) || !slices.Equal(DefaultToolsets, []string{"core", "audit"}) || len(opts.Allow) != 0 {
		t.Errorf("with nothing said the options are %+v (%v)", opts, err)
	}
	if opts, err = options("--allow-tools", "server_info"); err != nil || len(opts.Toolsets) != 0 || !slices.Equal(opts.Allow, []string{"server_info"}) {
		t.Errorf("an allow list alone = %+v, %v, want it to choose from every tool", opts, err)
	}
	if opts, err = options("--toolsets", allSets, "--deny-tools", getGlob, "--enable-write", "--enable-delete", "--ask"); err != nil || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || !slices.Equal(opts.Toolsets, []string{allSets}) || !slices.Equal(opts.Deny, []string{getGlob}) {
		t.Errorf("writes, deletes, asking and every toolset were asked for, and the options are %+v, %v", opts, err)
	}

	for _, alone := range []string{"--enable-delete", "--ask"} {
		if _, err := options(alone); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (RTORRENT_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}

// Connect is where a missing address, one that is not rTorrent's, a login for its own SCGI port and a certificate file that is not there are caught,
// before anything is sent.
func TestAConnectionThatCannotWorkIsRefusedBeforeAnythingIsSent(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		why string
		f   *FlagData
	}{
		{"no server", &FlagData{}},
		{"an address that is not rTorrent's", &FlagData{Server: "ftp://seedbox.example.net"}},
		{"a login for its own SCGI port", &FlagData{Server: "scgi://127.0.0.1:5000", Username: testUser, Password: testPassword}},
		{"a certificate authority file that is not there", &FlagData{Server: testServer, CAFile: "no-such-file.pem"}},
		{"a fingerprint that is not one", &FlagData{Server: testServer, Fingerprint: "nope"}},
		{"a password file that is not there", &FlagData{Server: testServer, PasswordFile: "no-such-file"}},
	} {
		if _, err := c.f.Connect(); err == nil {
			t.Errorf("a connection with %s was made", c.why)
		}
	}

	for _, f := range []*FlagData{
		{Server: testServer, Username: testUser, Password: testPassword},
		{Server: "scgi://127.0.0.1:5000", Untrusted: true},
		{Server: "/run/rtorrent/rpc.socket"},
		{Server: testServer, SkipCertificateCheck: true},
	} {
		if _, err := f.Connect(); err != nil {
			t.Errorf("a complete configuration was refused: %v", err)
		}
	}
}
