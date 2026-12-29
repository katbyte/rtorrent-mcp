package tools

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addWait is how long download_add waits for what it gave rTorrent to show as a download: a torrent at a web address is fetched first.
const addWait = 20 * time.Second

// addedKey is the d.custom key download_add marks what it loads with, to find it by when the torrent's hash is not known beforehand.
const addedKey = "rtorrent_mcp_added"

// maxTorrent is the largest .torrent file download_add sends: the largest torrents' files are a few MB.
const maxTorrent = 16 << 20

// hashesIn is what every tool that acts on downloads takes to name them.
type hashesIn struct {
	Hashes []string `json:"hashes"            jsonschema:"the downloads, by their hashes as download_list gives them: one or many"`
	DryRun bool     `json:"dry_run,omitempty" jsonschema:"say what would be done, and do nothing"`
}

// call is one command run on a download, with what it is given beside it.
type call struct {
	command string
	args    []any
}

// step is a change to one download: the commands it is, run in order, and how the answer says it.
type step struct {
	commands    []string
	would, done string
}

// heldByCheck is a download rTorrent will not start or resume: one whose data failed its last check, or that it closed as space ran low.
var heldByCheck = step{would: "is held back by rTorrent until its data is checked again, as its last check failed or space ran low: download_check checks it, and goes on with it"}

// stepTool queues a tool that changes the state of each download it is given, as plan says, and says what it did of each. plan answers no commands
// for a download that needs nothing, with why in would.
func stepTool(r *registry, name, description string, plan func(held) step) {
	add(r, writeTool, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in hashesIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		downloads, err := r.holding(ctx, in.Hashes)
		if err != nil {
			return nil, out, err
		}

		var unchanged []string
		for _, d := range downloads {
			s := plan(d)
			if len(s.commands) == 0 {
				unchanged = append(unchanged, fmt.Sprintf("%s %s", d.called(), s.would))

				continue
			}
			if !in.DryRun {
				for _, c := range s.commands {
					if err := r.conn.Call(ctx, c, []any{d.hash}, nil); err != nil {
						return nil, out, fmt.Errorf("%s: %w", d.called(), err)
					}
				}
			}
			out.did("would "+s.would+" %s", s.done+" %s", d.called())
		}
		if len(unchanged) > 0 {
			out.noted("nothing needed doing for %s", strings.Join(unchanged, "; "))
		}

		return nil, out, nil
	})
}

func registerDownloadWriteTools(r *registry) {
	registerDownloadAdd(r)

	stepTool(r, "download_start", "Start downloads: a stopped one opens its files and goes on fetching or seeding, and a paused one goes on where it was. dry_run says what would change.", func(d held) step {
		switch {
		case d.hashFailed != 0 && d.active == 0:
			return heldByCheck
		case d.state == 0:
			return step{commands: []string{"d.start"}, would: "start", done: "started"}
		case d.active == 0:
			return step{commands: []string{"d.resume"}, would: "go on with", done: "went on with"}
		}

		return step{would: "is " + d.status() + " already"}
	})
	stepTool(r, "download_stop", "Stop downloads: each stops fetching and seeding and closes its files, so its data can be moved or checked. download_start starts it again. dry_run says what would change.", func(d held) step {
		switch {
		case d.state != 0:
			return step{commands: []string{"d.stop", "d.close"}, would: "stop", done: "stopped"}
		case d.open != 0:
			return step{commands: []string{"d.close"}, would: "close the files of", done: "closed the files of"}
		}

		return step{would: "is stopped already"}
	})
	stepTool(r, "download_pause", "Pause downloads: each stops fetching and seeding for now and keeps its files open, so it goes on at once with download_resume. dry_run says what would change.", func(d held) step {
		switch {
		case d.state == 0:
			return step{would: "is stopped: download_start starts it"}
		case d.active == 0:
			return step{would: "is paused already"}
		}

		return step{commands: []string{"d.pause"}, would: "pause", done: "paused"}
	})
	stepTool(r, "download_resume", "Go on with paused downloads where they were; a stopped one is started. dry_run says what would change.", func(d held) step {
		switch {
		case d.hashFailed != 0 && d.active == 0:
			return heldByCheck
		case d.state == 0:
			return step{commands: []string{"d.start"}, would: "start", done: "started"}
		case d.active == 0:
			return step{commands: []string{"d.resume"}, would: "go on with", done: "went on with"}
		}

		return step{would: "is " + d.status() + " already"}
	})
	stepTool(r, "download_check", "Check downloads' data against their torrents, as after data was moved or copied in by hand: what is found good is kept, what is not is fetched again. The check runs on in the background; download_get says checking until it ends. dry_run says what would be checked.", func(d held) step {
		if d.hashing != 0 {
			return step{would: "is being checked already"}
		}

		return step{commands: []string{"d.check_hash"}, would: "check", done: "began checking"}
	})

	registerDownloadEdit(r)
	registerDownloadMove(r)
	registerDownloadRemove(r)
}

func registerDownloadAdd(r *registry) {
	type downloadAddIn struct {
		URL       string   `json:"url,omitempty"        jsonschema:"a web address rTorrent fetches the .torrent from, or a magnet link"`
		Path      string   `json:"path,omitempty"       jsonschema:"or a .torrent file on rTorrent's machine"`
		Data      string   `json:"data,omitempty"       jsonschema:"or the .torrent file itself, in base64"`
		LocalFile string   `json:"local_file,omitempty" jsonschema:"or a .torrent file on the machine this MCP server runs on, sent to rTorrent"`
		Start     *bool    `json:"start,omitempty"      jsonschema:"whether to start it once added; true unless given"`
		Directory string   `json:"directory,omitempty"  jsonschema:"the folder its data goes in, on rTorrent's machine; rTorrent's own default unless given"`
		Label     string   `json:"label,omitempty"      jsonschema:"its label"`
		Priority  string   `json:"priority,omitempty"   jsonschema:"off, low, normal or high; normal unless given"`
		Views     []string `json:"views,omitempty"      jsonschema:"views to put it in beside main, as view_list names them"`
		DryRun    bool     `json:"dry_run,omitempty"    jsonschema:"say what would be added, and add nothing"`
	}
	type downloadAddOut struct {
		changed
		Hash string `json:"hash,omitempty" jsonschema:"the new download's hash, which every other tool takes"`
		Name string `json:"name,omitempty" jsonschema:"its name; a magnet link's download is named for its hash until its torrent is fetched"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "download_add",
		Description: "Add a torrent to rTorrent: from a web address or a magnet link, a .torrent file on rTorrent's machine or on this one, or the file itself in base64. It starts at once unless start is false, in the folder, with the label, priority and views given, and the answer gives its hash. A torrent rTorrent holds already is refused. dry_run says what would be added.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadAddIn) (*mcp.CallToolResult, downloadAddOut, error) {
		out := downloadAddOut{Changes: []string{}, DryRun: in.DryRun}
		given := 0
		for _, s := range []string{in.URL, in.Path, in.Data, in.LocalFile} {
			if s != "" {
				given++
			}
		}
		if given != 1 {
			return nil, out, errors.New("give one of url, path, data and local_file: where the torrent comes from")
		}
		level := -1
		if in.Priority != "" {
			if level = slices.Index(priorities, in.Priority); level < 0 {
				return nil, out, fmt.Errorf("%q is no priority: it is off, low, normal or high", in.Priority)
			}
		}
		if in.Directory != "" && !path.IsAbs(in.Directory) {
			return nil, out, fmt.Errorf("the folder %q is not a whole path on rTorrent's machine, from /", in.Directory)
		}
		if err := r.viewsExist(ctx, in.Views); err != nil {
			return nil, out, err
		}

		// a torrent's hash is known beforehand from its file or a magnet link; from a web address or a file on rTorrent's machine it is learnt by
		// marking what is loaded and finding the mark
		var raw []byte
		var from string
		var err error
		switch {
		case in.Data != "":
			from = "the torrent given"
			if raw, err = base64.StdEncoding.DecodeString(strings.TrimSpace(in.Data)); err != nil {
				return nil, out, fmt.Errorf("data is not base64: %w", err)
			}
		case in.LocalFile != "":
			from = in.LocalFile
			if raw, err = readTorrent(in.LocalFile); err != nil {
				return nil, out, err
			}
		case strings.HasPrefix(in.URL, "magnet:"):
			from = "the magnet link"
			if out.Hash, err = magnetHash(in.URL); err != nil {
				return nil, out, err
			}
		case in.URL != "":
			from = in.URL
			if !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
				return nil, out, fmt.Errorf("%q is not a web address or a magnet link", in.URL)
			}
		default:
			from = in.Path
			if !path.IsAbs(in.Path) {
				return nil, out, fmt.Errorf("the file %q is not a whole path on rTorrent's machine, from /", in.Path)
			}
		}
		if raw != nil {
			if out.Hash, err = infoHash(raw); err != nil {
				return nil, out, fmt.Errorf("%s: %w", from, err)
			}
		}
		if out.Hash != "" {
			var name string
			if err := r.conn.Call(ctx, "d.name", []any{out.Hash}, &name); err == nil {
				return nil, out, fmt.Errorf("rTorrent holds this torrent already, as %s (%s)", name, out.Hash)
			} else if !isNotFound(err) {
				return nil, out, err
			}
		}

		start := in.Start == nil || *in.Start
		if in.DryRun {
			out.did("would add a download from %s", "", from)
			if start {
				out.did("would start it", "")
			}

			return nil, out, nil
		}

		token := make([]byte, 8)
		_, _ = rand.Read(token)
		mark := "d.custom.set=" + addedKey + "," + hex.EncodeToString(token)
		if raw != nil {
			err = r.conn.Call(ctx, "load.raw_verbose", []any{"", rtorrentrpc.Raw(raw), mark}, nil)
		} else {
			err = r.conn.Call(ctx, "load.verbose", []any{"", cmp.Or(in.URL, in.Path), mark}, nil)
		}
		if err != nil {
			return nil, out, fmt.Errorf("rTorrent did not take %s: %w", from, err)
		}
		if out.Hash, err = r.added(ctx, out.Hash, hex.EncodeToString(token)); err != nil {
			return nil, out, fmt.Errorf("%s: %w", from, err)
		}
		out.did("", "added a download from %s", from)

		set := func(command string, args ...any) error {
			if err := r.conn.Call(ctx, command, append([]any{out.Hash}, args...), nil); err != nil {
				return fmt.Errorf("the download %s was added, and was not set up as asked: %w", out.Hash, err)
			}

			return nil
		}
		steps := []struct {
			when    bool
			command string
			args    []any
			said    string
		}{
			{in.Directory != "", "d.directory.set", []any{in.Directory}, "put its data in " + in.Directory},
			{in.Label != "", "d.custom1.set", []any{in.Label}, "labelled it " + in.Label},
			{level >= 0, "d.priority.set", []any{level}, "gave it the priority " + in.Priority},
			{true, "d.custom.set", []any{addedKey, ""}, ""},
		}
		for _, s := range steps {
			if !s.when {
				continue
			}
			if err := set(s.command, s.args...); err != nil {
				return nil, out, err
			}
			if s.said != "" {
				out.did("", s.said)
			}
		}
		for _, v := range in.Views {
			if err := set("d.views.push_back_unique", v); err != nil {
				return nil, out, err
			}
			if err := set("view.set_visible", v); err != nil {
				return nil, out, err
			}
			out.did("", "put it in the view %s", v)
		}
		if start {
			if err := set("d.start"); err != nil {
				return nil, out, err
			}
			out.did("", "started it")
		}
		_ = r.conn.Call(ctx, "d.name", []any{out.Hash}, &out.Name)

		return nil, out, nil
	})
}

// readTorrent is a .torrent file on this machine, refused when it is too large to be one.
func readTorrent(name string) ([]byte, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, fmt.Errorf("the file %s cannot be read: %w", name, err)
	}
	if info.Size() > maxTorrent {
		return nil, fmt.Errorf("%s is %s, too large to be a .torrent file", name, sized(info.Size()))
	}

	return os.ReadFile(name) //nolint:gosec // G304: the file the caller named, sent only once it reads as a torrent
}

// added is the hash of what was loaded with the mark token, once rTorrent shows it as a download: the hash known beforehand, or the download that
// carries the mark. It waits addWait for it, as a torrent at a web address is fetched first.
func (r *registry) added(ctx context.Context, hash, token string) (string, error) {
	wait := cmp.Or(r.opts.addWait, addWait)
	deadline := time.Now().Add(wait)
	for {
		if hash != "" {
			var name string
			if err := r.conn.Call(ctx, "d.name", []any{hash}, &name); err == nil {
				return hash, nil
			} else if !isNotFound(err) {
				return "", err
			}
		} else {
			got, err := r.rt.DMulticall2(ctx, "", []any{"main", "d.hash=", "d.custom=" + addedKey})
			if err != nil {
				return "", err
			}
			for _, row := range got.Answer {
				if len(row) == 2 && text(row[1]) == token {
					return strings.ToUpper(text(row[0])), nil
				}
			}
		}

		if time.Now().After(deadline) {
			return "", fmt.Errorf("rTorrent took it and no download came of it in %s: rTorrent may hold this torrent already (download_list), or what it was given is not a torrent it could read or fetch", wait)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// viewsExist refuses views rTorrent does not have.
func (r *registry) viewsExist(ctx context.Context, views []string) error {
	if len(views) == 0 {
		return nil
	}

	have, err := r.rt.ViewList(ctx, "", nil)
	if err != nil {
		return err
	}
	for _, v := range views {
		if !slices.Contains(have.Answer, v) {
			return fmt.Errorf("rTorrent has no view %q: view_add makes one, and view_list names those it has", v)
		}
	}

	return nil
}

func registerDownloadEdit(r *registry) {
	type downloadEditIn struct {
		Hashes      []string          `json:"hashes"                 jsonschema:"the downloads, by their hashes as download_list gives them: one or many"`
		Label       *string           `json:"label,omitempty"        jsonschema:"their label; empty takes it away"`
		Priority    string            `json:"priority,omitempty"     jsonschema:"off, low, normal or high"`
		Throttle    *string           `json:"throttle,omitempty"     jsonschema:"the named throttle that limits them, as throttle_set makes one; empty for none"`
		AddViews    []string          `json:"add_views,omitempty"    jsonschema:"views to put them in, as view_list names them"`
		RemoveViews []string          `json:"remove_views,omitempty" jsonschema:"views to take them out of"`
		Custom      map[string]string `json:"custom,omitempty"       jsonschema:"what to keep on them by name, as other programs do in rTorrent's d.custom; an empty value clears one"`
		DryRun      bool              `json:"dry_run,omitempty"      jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "download_edit",
		Description: "Change downloads: their label, priority, throttle, the views they are in, and what other programs keep on them. Only what is given changes. A download is stopped for a moment to change its throttle, as rTorrent needs. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadEditIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		level := -1
		if in.Priority != "" {
			if level = slices.Index(priorities, in.Priority); level < 0 {
				return nil, out, fmt.Errorf("%q is no priority: it is off, low, normal or high", in.Priority)
			}
		}
		if err := r.viewsExist(ctx, slices.Concat(in.AddViews, in.RemoveViews)); err != nil {
			return nil, out, err
		}
		if in.Throttle != nil && *in.Throttle != "" {
			if err := r.throttleExists(ctx, *in.Throttle); err != nil {
				return nil, out, err
			}
		}
		downloads, err := r.holding(ctx, in.Hashes)
		if err != nil {
			return nil, out, err
		}

		for _, d := range downloads {
			var priority int64
			var throttle string
			var views []string
			custom := map[string]string{}
			if _, err := r.ask(ctx, d.hash, []question{{command: "d.priority", into: &priority}, {command: "d.throttle_name", into: &throttle}, {command: "d.views", into: &views}, {command: "d.custom.items", into: &custom}}); err != nil {
				return nil, out, err
			}

			var run []call
			if in.Label != nil && *in.Label != d.label {
				run = append(run, call{"d.custom1.set", []any{*in.Label}})
				out.did("would label %s %q", "labelled %s %q", d.called(), *in.Label)
			}
			if level >= 0 && int64(level) != priority {
				run = append(run, call{"d.priority.set", []any{level}})
				out.did("would give %s the priority %s", "gave %s the priority %s", d.called(), in.Priority)
			}
			for _, v := range in.AddViews {
				if !slices.Contains(views, v) {
					run = append(run, call{"d.views.push_back_unique", []any{v}}, call{"view.set_visible", []any{v}})
					out.did("would put %s in the view %s", "put %s in the view %s", d.called(), v)
				}
			}
			for _, v := range in.RemoveViews {
				if slices.Contains(views, v) {
					run = append(run, call{"d.views.remove", []any{v}}, call{"view.set_not_visible", []any{v}})
					out.did("would take %s out of the view %s", "took %s out of the view %s", d.called(), v)
				}
			}
			for _, k := range slices.Sorted(maps.Keys(in.Custom)) {
				if custom[k] != in.Custom[k] {
					run = append(run, call{"d.custom.set", []any{k, in.Custom[k]}})
					out.did("would set %s's %s to %q", "set %s's %s to %q", d.called(), k, in.Custom[k])
				}
			}
			// rTorrent changes the throttle only of a download that is not active, so an active one is stopped for it and started again
			if in.Throttle != nil && *in.Throttle != throttle {
				if d.active != 0 {
					run = append(run, call{"d.stop", nil}, call{"d.throttle_name.set", []any{*in.Throttle}}, call{"d.start", nil})
				} else {
					run = append(run, call{"d.throttle_name.set", []any{*in.Throttle}})
				}
				out.did("would limit %s by the throttle %q", "limited %s by the throttle %q", d.called(), *in.Throttle)
			}

			if in.DryRun {
				continue
			}
			for _, c := range run {
				if err := r.conn.Call(ctx, c.command, append([]any{d.hash}, c.args...), nil); err != nil {
					return nil, out, fmt.Errorf("%s: %w", d.called(), err)
				}
			}
		}

		return nil, out, nil
	})
}

func registerDownloadMove(r *registry) {
	type downloadMoveIn struct {
		Hashes    []string `json:"hashes"              jsonschema:"the downloads, by their hashes as download_list gives them: one or many"`
		Directory string   `json:"directory"           jsonschema:"the folder to move them to, on rTorrent's machine; it is made if it is not there"`
		MoveData  *bool    `json:"move_data,omitempty" jsonschema:"whether to move their data too; true unless given. False only tells rTorrent the data is there already, as after moving it by hand"`
		DryRun    bool     `json:"dry_run,omitempty"   jsonschema:"say what would move, and move nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "download_move",
		Description: "Move downloads' data to another folder on rTorrent's machine, and have rTorrent use it there: each is stopped, moved, and started again if it was going. Data that would land on a file of the same name is not moved. With move_data false only rTorrent is told, for data moved by hand. Needs rTorrent to trust this caller, as it runs mv. dry_run says what would move.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadMoveIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if !path.IsAbs(in.Directory) {
			return nil, out, fmt.Errorf("the folder %q is not a whole path on rTorrent's machine, from /", in.Directory)
		}
		dest := path.Clean(in.Directory)
		moveData := in.MoveData == nil || *in.MoveData
		downloads, err := r.holding(ctx, in.Hashes)
		if err != nil {
			return nil, out, err
		}

		for _, d := range downloads {
			folder := d.directory
			if d.multi != 0 {
				folder = path.Dir(d.directory)
			}
			if path.Clean(folder) == dest {
				out.noted("%s is in %s already", d.called(), dest)

				continue
			}
			if moveData {
				out.did("would move %s from %s to %s", "moved %s from %s to %s", d.called(), folder, dest)
			} else {
				out.did("would tell rTorrent %s is in %s", "told rTorrent %s is in %s", d.called(), dest)
			}
			if in.DryRun {
				continue
			}

			if err := r.move(ctx, d, dest, moveData); err != nil {
				return nil, out, err
			}
		}

		return nil, out, nil
	})
}

// move stops a download, moves its data into dest when asked, points rTorrent at it there, and starts it again as it was.
func (r *registry) move(ctx context.Context, d held, dest string, moveData bool) error {
	if moveData {
		// fail before anything is stopped when rTorrent will not run mv for this caller
		if err := r.shell(ctx, "true"); err != nil {
			return err
		}
	}

	run := func(command string, args ...any) error {
		return r.conn.Call(ctx, command, append([]any{d.hash}, args...), nil)
	}
	restore := func(err error) error {
		if d.state != 0 {
			_ = run("d.start")
			if d.active == 0 {
				_ = run("d.pause")
			}
		}

		return fmt.Errorf("%s was not moved, and is as it was: %w", d.called(), err)
	}

	if d.state != 0 {
		if err := run("d.stop"); err != nil {
			return restore(err)
		}
	}
	if err := run("d.close"); err != nil {
		return restore(err)
	}
	if moveData {
		script := `[ -e "$1" ] || exit 0
[ ! -e "$2/${1##*/}" ] || { echo "$2 has ${1##*/} in it already"; exit 1; }
mkdir -p -- "$2" && mv -- "$1" "$2/"`
		if err := r.shell(ctx, script, d.data(), dest); err != nil {
			return restore(err)
		}
	}
	if err := run("d.directory.set", dest); err != nil {
		return fmt.Errorf("%s's data was moved to %s, and rTorrent was not told: %w", d.called(), dest, err)
	}

	if d.state != 0 {
		if err := run("d.start"); err != nil {
			return fmt.Errorf("%s was moved to %s, and did not start again: %w", d.called(), dest, err)
		}
		if d.active == 0 {
			if err := run("d.pause"); err != nil {
				return fmt.Errorf("%s was moved to %s, and did not pause again: %w", d.called(), dest, err)
			}
		}
	}

	return nil
}

func registerDownloadRemove(r *registry) {
	type downloadRemoveIn struct {
		Hashes     []string `json:"hashes"                jsonschema:"the downloads, by their hashes as download_list gives them: one or many"`
		DeleteData bool     `json:"delete_data,omitempty" jsonschema:"delete their data from rTorrent's machine too; without it the data is left where it is"`
		Confirm    bool     `json:"confirm,omitempty"     jsonschema:"remove them: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "download_remove",
		Description: "Remove downloads from rTorrent, and with delete_data their data from its machine too, which cannot be undone; without it the data is left where it is. Without confirm nothing is removed, and the answer says what would go. Deleting data needs rTorrent to trust this caller, as it runs rm.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadRemoveIn) (*mcp.CallToolResult, removal, error) {
		out := removal{}
		downloads, err := r.holding(ctx, in.Hashes)
		if err != nil {
			return nil, out, err
		}

		var keep []string
		if in.DeleteData {
			var dflt, session string
			if _, err := r.ask(ctx, "", []question{{command: "directory.default", into: &dflt}, {command: "session.path", into: &session}}); err != nil {
				return nil, out, err
			}
			keep = []string{path.Clean(dflt), path.Clean(session)}
		}
		for _, d := range downloads {
			out.goes("the download %s, %s", d.called(), sized(d.size))
			if !in.DeleteData {
				continue
			}
			data := path.Clean(d.data())
			if !path.IsAbs(data) || strings.Count(data, "/") < 2 || slices.Contains(keep, data) {
				return nil, out, fmt.Errorf("%s's data is at %s, which is not deleted: it is not a download's own file or folder", d.called(), data)
			}
			out.goes("its data at %s, deleted from rTorrent's machine", data)
		}
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"
			if !in.DeleteData {
				out.Note += "; the data is left where it is unless delete_data is given"
			}

			return nil, out, nil
		}
		if in.DeleteData {
			if err := r.shell(ctx, "true"); err != nil {
				return nil, out, err
			}
		}

		for _, d := range downloads {
			if err := r.conn.Call(ctx, "d.erase", []any{d.hash}, nil); err != nil {
				return nil, out, fmt.Errorf("%s was not removed: %w", d.called(), err)
			}
			if in.DeleteData {
				if err := r.shell(ctx, `rm -rf -- "$1"`, path.Clean(d.data())); err != nil {
					return nil, out, fmt.Errorf("%s was removed, and its data at %s was not deleted: %w", d.called(), d.data(), err)
				}
			}
		}
		out.done()

		return nil, out, nil
	})
}
