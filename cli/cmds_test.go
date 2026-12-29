package cli

import (
	"bytes"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// isolate keeps a developer's own settings out of a run: with a real rTorrent configured in ~/.rtorrent-mcp or the environment, info would connect
// to it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

// standIn is a stand-in rTorrent that answers info, behind a login.
func standIn(t *testing.T) *rtorrenttest.Server {
	t.Helper()

	rt := rtorrenttest.New(t)
	rt.Answer("system.client_version", "0.16.31")
	rt.Answer("system.library_version", "0.16.30")
	rt.Login(testUser, testPassword)

	return rt
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"info", "serve", "tools", "version"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "rtorrent-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "rtorrent-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to rTorrent refuses to start without an address, before anything is sent.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoNeedsAnAddress(t *testing.T) {
	if _, err := run(t, "info"); err == nil || !strings.Contains(err.Error(), "RTORRENT_SERVER") {
		t.Errorf("info with nothing configured = %v, want a complaint naming RTORRENT_SERVER", err)
	}
}

// info is how someone finds out their settings are right, so it has to go the whole way: reach rTorrent, give the login, and print what it runs.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoPrintsTheRTorrentItReaches(t *testing.T) {
	rt := standIn(t)

	out, err := run(t, "info", "--server", rt.URL(), "--username", testUser, "--password", testPassword)
	if want := "rTorrent 0.16.31 (libtorrent 0.16.30) at " + rt.URL() + "\n"; err != nil || out != want {
		t.Errorf("info printed %q (%v), want %q", out, err, want)
	}

	// its own SCGI port has no login
	if out, err := run(t, "info", "--server", rt.SCGI()); err != nil || !strings.HasPrefix(out, "rTorrent 0.16.31 (libtorrent 0.16.30) at scgi://") {
		t.Errorf("info over SCGI printed %q (%v)", out, err)
	}
}

// A login the web server refuses says it is the login, and never prints the password; one command of the two refused is said too.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoSaysWhatIsWrong(t *testing.T) {
	rt := standIn(t)

	_, err := run(t, "info", "--server", rt.URL(), "--username", testUser, "--password", "wrong-"+testPassword)
	if err == nil || !strings.Contains(err.Error(), "the login was refused") || strings.Contains(err.Error(), testPassword) {
		t.Errorf("info with a wrong password = %v, want it to say the login was refused without quoting it", err)
	}

	rt.Refuse("system.library_version", rtorrenttest.ErrUntrusted)
	if _, err := run(t, "info", "--server", rt.URL(), "--username", testUser, "--password", testPassword); err == nil || !strings.Contains(err.Error(), "untrusted") {
		t.Errorf("info with one command refused = %v", err)
	}
}

// The password can come from a file, as a secret is handed to a container, but not from a file and a flag at once.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoTakesThePasswordFromAFile(t *testing.T) {
	rt := standIn(t)
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte(testPassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if out, err := run(t, "info", "--server", rt.URL(), "--username", testUser, "--password-file", file); err != nil || !strings.HasPrefix(out, "rTorrent 0.16.31") {
		t.Errorf("info with a password file = %q, %v", out, err)
	}
	if _, err := run(t, "info", "--server", rt.URL(), "--username", testUser, "--password", testPassword, "--password-file", file); err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Errorf("info with the password given twice = %v, want it refused", err)
	}
}

// A certificate the system does not take is answered by the flags that let it be taken.
func TestACertificateErrorNamesTheFlagsThatAnswerIt(t *testing.T) {
	t.Parallel()

	if err := hinted(x509.HostnameError{Certificate: &x509.Certificate{}, Host: "seedbox"}); !strings.Contains(err.Error(), "--fingerprint") {
		t.Errorf("a certificate made out to another name = %v", err)
	}
	if err := hinted(errors.New("connection refused")); err.Error() != "connection refused" {
		t.Errorf("another error = %v", err)
	}
}
