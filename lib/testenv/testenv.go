// Package testenv is the throwaway rTorrent the live suites run against, as .scripts/testenv.sh starts it and says where it is, and the made-up
// downloads every suite finds loaded in it.
package testenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/katbyte/pandorest/shapes"
	"github.com/katbyte/rtorrent-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// The environment .scripts/testenv.sh sets for a suite.
const (
	EnvServer    = "RTORRENT_TEST_SERVER"    // rTorrent behind nginx and a login: http://127.0.0.1:<port>/RPC2
	EnvSCGI      = "RTORRENT_TEST_SCGI"      // rTorrent's own port: scgi://127.0.0.1:<port>
	EnvUser      = "RTORRENT_TEST_USER"      // the login nginx asks for
	EnvPassword  = "RTORRENT_TEST_PASSWORD"  //nolint:gosec // G101: the name of a setting, not a password
	EnvContainer = "RTORRENT_TEST_CONTAINER" // the container rTorrent runs in
	EnvData      = "RTORRENT_TEST_DATA"      // where the made-up downloads' data is, inside the container
	EnvTorrents  = "RTORRENT_TEST_TORRENTS"  // where their .torrent files are, inside the container
	// EnvAnswers names the file what every command answered is merged into, for the generated client's types; only the SDK's suite sets it
	EnvAnswers = "RTORRENT_TEST_ANSWERS"
)

// ErrNotStarted is a suite run with no test rTorrent to run against.
var ErrNotStarted = errors.New(`no test rTorrent: RTORRENT_TEST_SERVER and the rest must be set: eval "$(make testenv-up)", or use "make testacc"`)

// Env is the throwaway rTorrent a suite runs against.
type Env struct {
	Server    string
	SCGI      string
	User      string
	Password  string
	Container string
	Data      string
	Torrents  string

	answers string
	seen    *shapes.Notes
}

// FromEnv reads the throwaway rTorrent from the environment, ErrNotStarted when there is none.
func FromEnv() (*Env, error) {
	e := &Env{
		Server: os.Getenv(EnvServer), SCGI: os.Getenv(EnvSCGI), User: os.Getenv(EnvUser), Password: os.Getenv(EnvPassword),
		Container: os.Getenv(EnvContainer), Data: os.Getenv(EnvData), Torrents: os.Getenv(EnvTorrents),
		answers: os.Getenv(EnvAnswers), seen: &shapes.Notes{Rules: workarounds.Answers},
	}
	if e.Server == "" || e.SCGI == "" || e.Torrents == "" || e.Container == "" {
		return nil, ErrNotStarted
	}

	return e, nil
}

// throwaway checks the rTorrent is the one .scripts/testenv.sh started: on this machine, and published by the container it named, through nginx
// and on its own port.
func (e *Env) throwaway(ctx context.Context) error {
	for _, c := range []struct{ name, address, port string }{{EnvServer, e.Server, "8000/tcp"}, {EnvSCGI, e.SCGI, "5000/tcp"}} {
		u, err := url.Parse(c.address)
		if err != nil {
			return fmt.Errorf("%s %q does not read: %w", c.name, c.address, err)
		}
		if host := u.Hostname(); host != "127.0.0.1" && host != "localhost" {
			return fmt.Errorf("%s is %s: the live tests run only against the rTorrent .scripts/testenv.sh starts on this machine", c.name, host)
		}

		out, err := exec.CommandContext(ctx, "docker", "port", e.Container, c.port).Output() //nolint:gosec // G204: the container the tests were told to use
		if err != nil {
			return fmt.Errorf("the container %q is not running the test rTorrent: %w", e.Container, err)
		}
		if !publishes(string(out), u.Port()) {
			return fmt.Errorf("the container %s publishes %s at %s, not at %s", e.Container, c.port, strings.TrimSpace(string(out)), u.Host)
		}
	}

	return nil
}

// publishes says whether what docker port printed has the port on this machine.
func publishes(out, port string) bool {
	for line := range strings.Lines(out) {
		if strings.HasSuffix(strings.TrimSpace(line), ":"+port) {
			return true
		}
	}

	return false
}

// Exec runs a command in rTorrent's container as the user rTorrent runs as, for what a test checks or makes outside rTorrent: a file there, a torrent
// made of it. What it printed is the answer.
func (e *Env) Exec(ctx context.Context, args ...string) (string, error) {
	cmd := append([]string{"exec", "-u", "rtorrent", e.Container}, args...)
	out, err := exec.CommandContext(ctx, "docker", cmd...).CombinedOutput() //nolint:gosec // G204: the tests' own commands, in their own container
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, out)
	}

	return string(out), nil
}

// Connect is a connection to the rTorrent through nginx and its login, as a seedbox is reached, which notes what every command answers when
// that was asked for.
func (e *Env) Connect(opts rtorrentrpc.Options) (*rtorrentrpc.Conn, error) {
	opts.Username, opts.Password = e.User, e.Password

	return rtorrentrpc.Dial(e.Server, e.noting(opts))
}

// ConnectSCGI is a connection to rTorrent's own port, with no login, noting answers as Connect does.
func (e *Env) ConnectSCGI(opts rtorrentrpc.Options) (*rtorrentrpc.Conn, error) {
	return rtorrentrpc.Dial(e.SCGI, e.noting(opts))
}

// Client is the generated client over Connect.
func (e *Env) Client() (*rtorrent.Client, error) {
	conn, err := e.Connect(rtorrentrpc.Options{})
	if err != nil {
		return nil, err
	}

	return rtorrent.New(conn)
}

// noting has the connection hand every answer to the notes, when the suite keeps them, alongside any hook of its own.
func (e *Env) noting(opts rtorrentrpc.Options) rtorrentrpc.Options {
	if e.answers == "" {
		return opts
	}
	own := opts.Answers
	opts.Answers = func(method string, answer json.RawMessage) {
		e.seen.Note(method, answer)
		if own != nil {
			own(method, answer)
		}
	}

	return opts
}

// Notes are what the suite has heard each command answer, for the sweep to add to.
func (e *Env) Notes() *shapes.Notes { return e.seen }

// Save merges what was heard this run into the file of answers, where one was named. A suite calls it once, after its tests. After an answer
// that could not be read, nothing is saved.
func (e *Env) Save() error {
	if e.answers == "" {
		return nil
	}

	return e.seen.Save(e.answers)
}
