package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "rtorrent-mcp"
	// envPrefix starts every environment variable the tool reads: RTORRENT_SERVER for --server
	envPrefix = "RTORRENT"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Server               string
	Username             string
	Password             string
	PasswordFile         string
	Fingerprint          string
	CAFile               string
	SkipCertificateCheck bool
	Untrusted            bool

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Server, "server", "s", "", "where rTorrent is reached: the web server in front of it, e.g. https://seedbox.example.net/RPC2, its own SCGI port, scgi://127.0.0.1:5000, or its socket, /run/rtorrent/rpc.socket")
	pflags.StringVarP(&f.Username, "username", "u", "", "the login of the web server in front of rTorrent, when it asks for one")
	pflags.StringVar(&f.Password, "password", "", "the password of that login (consider exporting to RTORRENT_PASSWORD instead)")
	pflags.StringVar(&f.PasswordFile, "password-file", "", "a file holding the password, in place of --password")
	pflags.StringVar(&f.Fingerprint, "fingerprint", "", "the SHA-256 fingerprint of the web server's certificate: only a server showing that certificate is spoken to")
	pflags.StringVar(&f.CAFile, "ca-file", "", "a PEM file of the authority that signed the web server's certificate, for one not signed by an authority the system trusts")
	pflags.BoolVar(&f.SkipCertificateCheck, "skip-certificate-check", false, "take whatever certificate the web server shows: nothing then says it is the server that answers, and the password is sent all the same")
	pflags.BoolVar(&f.Untrusted, "untrusted", false, "over SCGI, ask rTorrent to run only what it marks safe for a caller it does not trust: none of the commands that run a program or make others")

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, "+strings.Join(tools.ToolsetOrder, ", ")+" (core and audit by default; core is always included), or a resource family like download")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting
// calls it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no
// list of every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// connection fills the settings, and refuses to start a command that talks to rTorrent without an address, before anything is sent.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" {
		return errors.New("server parameter can't be empty: give where rTorrent is reached, as --server or RTORRENT_SERVER")
	}

	return nil
}

// password is the web server's password, from --password or the file --password-file names.
func (f *FlagData) password() (string, error) {
	if f.PasswordFile == "" {
		return f.Password, nil
	}
	if f.Password != "" {
		return "", errors.New("the password is given twice, as password and as password-file: give one")
	}

	text, err := os.ReadFile(f.PasswordFile)
	if err != nil {
		return "", fmt.Errorf("reading the password file: %w", err)
	}

	return strings.TrimSpace(string(text)), nil
}

// Connect is a connection to the configured rTorrent, which says what it does in the process's log at the level --log sets, with the password
// hidden. Nothing is sent until it is first called on.
func (f *FlagData) Connect() (*rtorrentrpc.Conn, error) {
	password, err := f.password()
	if err != nil {
		return nil, err
	}

	trust, err := httpc.Certificate{Fingerprint: f.Fingerprint, CAFile: f.CAFile, SkipCheck: f.SkipCertificateCheck}.TLS()
	if err != nil {
		return nil, err
	}

	return rtorrentrpc.Dial(f.Server, rtorrentrpc.Options{Username: f.Username, Password: password, TLS: trust, Untrusted: f.Untrusted, Log: clog.Log})
}

// hinted is a connection's error with the flags that answer it added, where there are any: a person at a command line needs the names of the flags.
func hinted(err error) error {
	_, otherName := errors.AsType[x509.HostnameError](err)
	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)

	switch {
	case otherName, untrusted:
		return fmt.Errorf("%w (--fingerprint, as the web server's certificate shows it, or --ca-file or --skip-certificate-check)", err)
	default:
		return err
	}
}

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to know which rTorrent this is, what it
// holds and what is wrong; nothing that writes. Every tool's definition is spent from a client's context before a question is asked, so the rest is
// asked for with --toolsets, or --toolsets all for everything.
var DefaultToolsets = []string{"core", "audit"}

// ToolOptions maps the flags onto the tool registration options. An allow list with no --toolsets is the whole choice: it already says which tools to
// load, so the default set is not added to it. Beside --toolsets it adds its tools to the sets.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
	}, nil
}
