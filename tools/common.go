package tools

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
)

// Instructions are what a client is told on connecting, after what go-kt says of every server: the rules that hold between these tools, said once so
// that no tool's description has to.
var Instructions = []string{
	"A download is named by its hash, the 40 hex digits download_list gives it. A tool that acts on downloads takes hashes, one or many, and does nothing to any of them when one is not held.",
	"A tool that changes something takes dry_run, which says what it would do and does nothing. One that removes something does nothing without confirm, and answers what would go.",
	"Every list takes limit (100 unless given, 1000 at most) and offset, and answers total, offset and, while there is another page, the next_offset to pass back as offset.",
	"Sizes are in bytes, rates in bytes a second, and times in RFC 3339, in UTC. A ratio is what was sent over what was fetched: 2 is twice as much sent.",
}

// when is a time as rTorrent gives one, seconds since 1970, as an answer gives one: "" for none, which rTorrent writes as 0.
func when(seconds int64) string {
	if seconds <= 0 {
		return ""
	}

	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}

// text is an answer that is text, or "" for one that is not.
func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}

	return ""
}

// number is an answer that is a number, or 0 for one that is not. An answer has been through JSON, so a number is a float64.
func number(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}

	return 0
}

// percent is how much of a whole a part is, in hundredths, rounded down: 0 for a whole of nothing.
func percent(part, whole int64) int {
	if whole <= 0 {
		return 0
	}

	return int(part * 100 / whole)
}

// isNotFound says whether rTorrent refused a command for a download it does not hold.
func isNotFound(err error) bool { return client.IsRefusedCall(err, "ENOENT") }

// trackerMessage is the command for what a tracker said went wrong the last time it was asked, which an rTorrent older than the one these tools
// were made for may not have.
const trackerMessage = "t.error_message"

// lacks says whether rTorrent refused a call because it has no such command, as an older release does: asked on its own, or within a multicall.
func lacks(err error, command string) bool {
	if err == nil {
		return false
	}
	said := err.Error()

	return strings.Contains(said, `"`+command+`" does not exist`) || strings.Contains(said, "'"+command+"' not defined")
}

// withTrackerMessage is what each tracker is asked, with what it last said went wrong asked last, unless this rTorrent was found to have no such
// command.
func (r *registry) withTrackerMessage(commands ...any) []any {
	if r.noTrackerMessage.Load() {
		return commands
	}

	return append(commands, trackerMessage+"=")
}

// ask runs each command on the target in one request and hands each answer to its place. A command rTorrent refuses is an error that names it,
// unless it is optional: what rTorrent will not tell a caller it does not trust, say. Those it refused are named in left.
func (r *registry) ask(ctx context.Context, target string, asks []question) (left []string, err error) {
	requests := make([]rtorrentrpc.Request, len(asks))
	into := make([]any, len(asks))
	for i, a := range asks {
		requests[i] = rtorrentrpc.Request{Method: a.command, Params: append([]any{target}, a.args...)}
		into[i] = a.into
	}

	errs, err := r.conn.Multicall(ctx, requests, into)
	if err != nil {
		return nil, err
	}
	var failed []error
	for i, a := range asks {
		switch err := errs[i]; {
		case err == nil:
		case a.optional:
			left = append(left, a.command)
		default:
			failed = append(failed, err)
		}
	}

	return left, errors.Join(failed...)
}

// question is one command ask runs: its name, what it is given beside the target, where its answer goes, and whether it may be refused.
type question struct {
	command  string
	args     []any
	into     any
	optional bool
}

// noSuch is the error for a download rTorrent does not hold.
func noSuch(hash string) error {
	return fmt.Errorf("rTorrent holds no download %s: download_list gives the hash of each it holds", strings.ToUpper(hash))
}

// hashesOf is the hashes a tool was given, each as rTorrent writes it, once each: one that is not 40 hex digits is refused before rTorrent is asked.
func hashesOf(given []string) ([]string, error) {
	var out []string
	for _, h := range given {
		h = strings.ToUpper(strings.TrimSpace(h))
		if _, err := hex.DecodeString(h); err != nil || len(h) != 40 {
			return nil, fmt.Errorf("%q is not a download's hash: a hash is 40 hex digits, as download_list gives it", h)
		}
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no download was named: hashes takes the hash of each, as download_list gives it")
	}

	return out, nil
}

// held is a download as a change to it needs it read first: what it is called, where its data is, and the state it is in.
type held struct {
	hash, name, directory                                  string
	state, active, open, complete, hashing, multi, private int64
	size, left                                             int64
	label                                                  string
	hashFailed                                             int64
}

// heldCommands are what each download a change acts on is asked first, in the order heldOf reads them.
var heldCommands = []string{"d.name", "d.directory", "d.state", "d.is_active", "d.is_open", "d.complete", "d.hashing", "d.is_multi_file", "d.is_private", "d.size_bytes", "d.left_bytes", "d.custom1", "d.hashing_failed"}

// heldOf is a download from what heldCommands answered.
func heldOf(hash string, a []any) held {
	return held{
		hash: hash, name: text(a[0]), directory: text(a[1]), state: number(a[2]), active: number(a[3]), open: number(a[4]), complete: number(a[5]),
		hashing: number(a[6]), multi: number(a[7]), private: number(a[8]), size: number(a[9]), left: number(a[10]), label: text(a[11]), hashFailed: number(a[12]),
	}
}

// status is the state a download is in, as download_list says it.
func (h held) status() string { return stateOf(h.hashing, h.state, h.active, h.complete != 0) }

// data is where a download's data is: its file, or the folder of its files. rTorrent's own d.base_path is empty until it is opened, so it is worked
// out from its folder, which for a download of many files is the folder of them.
func (h held) data() string {
	if h.multi != 0 {
		return h.directory
	}

	return strings.TrimSuffix(h.directory, "/") + "/" + h.name
}

// called is how a change names a download: its name, then its hash.
func (h held) called() string { return fmt.Sprintf("%s (%s)", h.name, h.hash) }

// stateOf is a download's state as the tools say it, from what rTorrent answers: whether it is being checked, started, active, and complete.
func stateOf(hashing, state, active int64, complete bool) string {
	switch {
	case hashing != 0:
		return "checking"
	case state == 0:
		return "stopped"
	case active == 0:
		return "paused"
	case complete:
		return "seeding"
	default:
		return "downloading"
	}
}

// holding reads each download the hashes name, in one request, in the order given. A hash rTorrent does not hold is an error naming every such one,
// so a change to many is made to all of them or none.
func (r *registry) holding(ctx context.Context, given []string) ([]held, error) {
	hashes, err := hashesOf(given)
	if err != nil {
		return nil, err
	}

	n := len(heldCommands)
	requests := make([]rtorrentrpc.Request, 0, len(hashes)*n)
	answers := make([]any, len(hashes)*n)
	into := make([]any, len(answers))
	for i, h := range hashes {
		for j, c := range heldCommands {
			requests = append(requests, rtorrentrpc.Request{Method: c, Params: []any{h}})
			into[i*n+j] = &answers[i*n+j]
		}
	}
	errs, err := r.conn.Multicall(ctx, requests, into)
	if err != nil {
		return nil, err
	}

	var missing []string
	out := make([]held, 0, len(hashes))
	for i, h := range hashes {
		var failed error
		for j := range n {
			if errs[i*n+j] != nil {
				failed = errs[i*n+j]

				break
			}
		}
		switch {
		case isNotFound(failed):
			missing = append(missing, h)
		case failed != nil:
			return nil, failed
		default:
			out = append(out, heldOf(h, answers[i*n:(i+1)*n]))
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("rTorrent holds no download %s, so nothing was done: download_list gives the hash of each it holds", strings.Join(missing, ", "))
	}

	return out, nil
}

// shell runs a script with sh on rTorrent's machine, failing with what it printed when it fails. What the script works on is passed to it as $1 and
// on, never written into it, so a path is never read as part of the script. rTorrent runs a program only for a caller it trusts.
func (r *registry) shell(ctx context.Context, script string, args ...string) error {
	_, err := r.capture(ctx, script, args...)

	return err
}

// errUntrusted is rTorrent refusing to run a program for a caller it does not trust.
var errUntrusted = errors.New("rTorrent runs no program for a caller it does not trust")

// capture is shell, answering what the script printed. rTorrent does nothing else while the script runs, so one is kept short.
func (r *registry) capture(ctx context.Context, script string, args ...string) (string, error) {
	params := make([]any, 0, 5+len(args))
	params = append(params, "", "sh", "-c", "{ "+script+"\n} 2>&1; printf '\\nrc=%s' \"$?\"", "sh")
	for _, a := range args {
		params = append(params, a)
	}

	var out string
	if err := r.conn.Call(ctx, "execute.capture_nothrow", params, &out); err != nil {
		if client.IsRefusedCall(err, "EACCES") {
			return "", fmt.Errorf("%w, and this needs one on its machine: connect without --untrusted", errUntrusted)
		}

		return "", err
	}
	at := strings.LastIndex(out, "\nrc=")
	if at < 0 {
		return "", fmt.Errorf("on rTorrent's machine, sh said %q, not whether it worked", out)
	}
	said, rc := out[:at], strings.TrimSpace(out[at+4:])
	if rc != "0" {
		return "", fmt.Errorf("on rTorrent's machine: %s", cmp.Or(strings.TrimSpace(said), "it failed and said nothing"))
	}

	return said, nil
}
