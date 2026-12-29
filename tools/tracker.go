package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// trackersOf is each of a download's trackers: where it is asked, and whether it is.
func (r *registry) trackersOf(ctx context.Context, hash string) (urls []string, enabled []bool, err error) {
	got, err := r.rt.TMulticall(ctx, hash, []any{"", "t.url=", "t.is_enabled="})
	if err != nil {
		if isNotFound(err) {
			return nil, nil, noSuch(hash)
		}

		return nil, nil, err
	}

	for _, row := range got.Answer {
		if len(row) == 2 {
			urls, enabled = append(urls, text(row[0])), append(enabled, number(row[1]) != 0)
		}
	}

	return urls, enabled, nil
}

// trackerAt is how an answer names a tracker: its host, without the rest of its address, which for a private tracker holds a key of the caller's.
func trackerAt(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		return u.Host
	}

	return "with no address"
}

func registerTrackerTools(r *registry) {
	type trackerAddIn struct {
		Hashes []string `json:"hashes"            jsonschema:"the downloads, by their hashes as download_list gives them: one or many"`
		URL    string   `json:"url"               jsonschema:"the tracker's announce address: http://, https:// or udp://"`
		DryRun bool     `json:"dry_run,omitempty" jsonschema:"say what would be added, and add nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tracker_add",
		Description: "Add a tracker to downloads, asked after the ones they have. A download that has it already is left as it is. rTorrent asks it at the next announce; tracker_announce asks now. dry_run says what would be added.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in trackerAddIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if u, err := url.Parse(in.URL); err != nil || !slices.Contains([]string{"http", "https", "udp"}, u.Scheme) || u.Host == "" {
			return nil, out, fmt.Errorf("%q is not a tracker's address: one is http://, https:// or udp://, then where it is", in.URL)
		}
		downloads, err := r.holding(ctx, in.Hashes)
		if err != nil {
			return nil, out, err
		}

		for _, d := range downloads {
			urls, _, err := r.trackersOf(ctx, d.hash)
			if err != nil {
				return nil, out, err
			}
			if slices.Contains(urls, in.URL) {
				out.noted("%s has the tracker already", d.called())

				continue
			}
			out.did("would add the tracker to %s", "added the tracker to %s", d.called())
			if in.DryRun {
				continue
			}
			// a tracker goes in a group of its own after the download's: rTorrent asks a group's trackers before the next group's
			if err := r.conn.Call(ctx, "d.tracker.insert", []any{d.hash, strconv.Itoa(len(urls)), in.URL}, nil); err != nil {
				return nil, out, fmt.Errorf("the tracker was not added to %s: %w", d.called(), err)
			}
		}

		return nil, out, nil
	})

	type trackerEditIn struct {
		Hash    string `json:"hash"              jsonschema:"the download's info hash, as download_list gives it"`
		Index   *int   `json:"index,omitempty"   jsonschema:"the tracker, by its place as download_get gives it"`
		URL     string `json:"url,omitempty"     jsonschema:"or by its address"`
		Enabled bool   `json:"enabled"           jsonschema:"whether rTorrent asks it: false stops asking it, and keeps it on the download"`
		DryRun  bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "tracker_edit",
		Description: "Turn one of a download's trackers off or on: rTorrent stops asking one that is off, and keeps it, as rTorrent removes none. The tracker is named by its place, from download_get, or its address. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in trackerEditIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		hash := strings.ToUpper(strings.TrimSpace(in.Hash))
		urls, enabled, err := r.trackersOf(ctx, hash)
		if err != nil {
			return nil, out, err
		}

		at := slices.Index(urls, in.URL)
		switch {
		case in.Index != nil:
			if *in.Index < 0 || *in.Index >= len(urls) {
				return nil, out, fmt.Errorf("the download has no tracker %d: it has %d, from 0", *in.Index, len(urls))
			}
			at = *in.Index
		case in.URL == "":
			return nil, out, errors.New("no tracker was named: index takes its place, as download_get gives it, or url its address")
		case at < 0:
			return nil, out, errors.New("the download has no tracker at that address: download_get lists those it has")
		}

		onOff := map[bool]string{true: "on", false: "off"}[in.Enabled]
		if enabled[at] == in.Enabled {
			out.noted("the tracker %d, at %s, is %s already", at, trackerAt(urls[at]), onOff)

			return nil, out, nil
		}
		out.did("would turn the tracker %d, at %s, %s", "turned the tracker %d, at %s, %s", at, trackerAt(urls[at]), onOff)
		if in.DryRun {
			return nil, out, nil
		}
		value := 0
		if in.Enabled {
			value = 1
		}
		if err := r.conn.Call(ctx, "t.is_enabled.set", []any{hash + ":t" + strconv.Itoa(at), value}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("the tracker %d was not turned %s: %w", at, onOff, err)
		}

		return nil, out, nil
	})

	stepTool(r, "tracker_announce", "Have downloads ask their trackers for peers now, rather than when rTorrent next would, as after a tracker was added or a tracker said it was busy. dry_run says what would be asked.", func(d held) step {
		if d.state == 0 {
			return step{would: "is stopped, and rTorrent asks trackers only for a started download"}
		}

		return step{commands: []string{"d.tracker_announce"}, would: "ask the trackers of", done: "asked the trackers of"}
	})

	type peerAddIn struct {
		Hash    string `json:"hash"              jsonschema:"the download's info hash, as download_list gives it"`
		Address string `json:"address"           jsonschema:"the peer to connect to, as host:port"`
		DryRun  bool   `json:"dry_run,omitempty" jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "peer_add",
		Description: "Have a download connect to a peer it was not given by a tracker, such as one's own seedbox. rTorrent tries it at once; download_get shows it once it is connected. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in peerAddIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if _, port, err := net.SplitHostPort(in.Address); err != nil || port == "" {
			return nil, out, fmt.Errorf("%q is not a peer's address: one is host:port", in.Address)
		}
		downloads, err := r.holding(ctx, []string{in.Hash})
		if err != nil {
			return nil, out, err
		}

		out.did("would have %s connect to %s", "had %s connect to %s", downloads[0].called(), in.Address)
		if in.DryRun {
			return nil, out, nil
		}
		if err := r.conn.Call(ctx, "add_peer", []any{downloads[0].hash, in.Address}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("rTorrent did not take the peer %s: %w", in.Address, err)
		}

		return nil, out, nil
	})

	type peerEditIn struct {
		Hash   string `json:"hash"              jsonschema:"the download's info hash, as download_list gives it"`
		ID     string `json:"id"                jsonschema:"the peer's id, as download_get gives it"`
		Action string `json:"action"            jsonschema:"disconnect; snub or unsnub, to stop or go on sending to it; ban, which disconnects it and takes it no more, or unban"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be done, and do nothing"`
	}
	pastTense := map[string]string{"disconnect": "disconnected", "snub": "snubbed", "unsnub": "unsnubbed", "ban": "banned", "unban": "unbanned"}
	actions := map[string][]call{
		"disconnect": {{"p.disconnect", nil}},
		"snub":       {{"p.snubbed.set", []any{1}}},
		"unsnub":     {{"p.snubbed.set", []any{0}}},
		"ban":        {{"p.banned.set", []any{1}}, {"p.disconnect", nil}},
		"unban":      {{"p.banned.set", []any{0}}},
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "peer_edit",
		Description: "Act on a peer a download is connected to: disconnect it, snub it so nothing more is sent to it, or ban it, which disconnects it and takes it no more for that download. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in peerEditIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		steps, ok := actions[in.Action]
		if !ok {
			return nil, out, fmt.Errorf("%q is no action: it is disconnect, snub, unsnub, ban or unban", in.Action)
		}
		hash := strings.ToUpper(strings.TrimSpace(in.Hash))
		got, err := r.rt.PMulticall(ctx, hash, []any{"", "p.id=", "p.address="})
		if err != nil {
			if isNotFound(err) {
				return nil, out, noSuch(hash)
			}

			return nil, out, err
		}
		id := strings.ToUpper(strings.TrimSpace(in.ID))
		at := slices.IndexFunc(got.Answer, func(row []any) bool { return len(row) == 2 && strings.EqualFold(text(row[0]), id) })
		if at < 0 {
			return nil, out, fmt.Errorf("the download is connected to no peer %s: download_get lists those it is", in.ID)
		}

		peer := text(got.Answer[at][1])
		out.did("would "+in.Action+" the peer %s", pastTense[in.Action]+" the peer %s", peer)
		if in.DryRun {
			return nil, out, nil
		}
		for _, s := range steps {
			if err := r.conn.Call(ctx, s.command, append([]any{hash + ":p" + text(got.Answer[at][0])}, s.args...), nil); err != nil {
				return nil, changed{}, fmt.Errorf("the peer %s: %w", peer, err)
			}
		}

		return nil, out, nil
	})
}

// trackerFields are what tracker_list asks of each download, its trackers last, in one request.
var trackerFields = []any{"d.hash=", "d.state=", "d.is_active=", "d.hashing=", "d.complete=", "d.size_bytes=", "d.completed_bytes=", "d.up.total=", "t.multicall=,t.url=,t.is_enabled=,t.failed_counter=,t.failed_time_last=,t.success_time_last="}

func registerTrackerListTool(r *registry) {
	type tracker struct {
		Tracker   string         `json:"tracker"        jsonschema:"the tracker's host, without the rest of its address; empty for the downloads with none"`
		Downloads int            `json:"downloads"      jsonschema:"how many downloads it serves"`
		ByState   map[string]int `json:"by_state"       jsonschema:"how many of those are in each state"`
		SizeBytes int64          `json:"size_bytes"     jsonschema:"the size of all of them together"`
		DoneBytes int64          `json:"done_bytes"     jsonschema:"how much of that is here"`
		UpTotal   int64          `json:"uploaded_bytes" jsonschema:"bytes they have sent to peers"`
		Ratio     float64        `json:"ratio"          jsonschema:"what they have sent over what is here"`
		Failing   int            `json:"failing"        jsonschema:"how many of those started that it did not answer the last time it was asked"`
	}
	type trackerListIn struct {
		mcpregistry.PageIn
	}
	type trackerListOut struct {
		Trackers []tracker `json:"trackers" jsonschema:"every tracker the downloads have, by host, with the downloads that have none last"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tracker_list",
		Description: "List the trackers the downloads have, by host: how many downloads each serves, in which states, their size, what they have sent and their ratio together, and how many it is not answering for. A download with trackers at two hosts counts at each.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in trackerListIn) (*mcp.CallToolResult, trackerListOut, error) {
		out := trackerListOut{}
		got, err := r.rt.DMulticall2(ctx, "", append([]any{"main"}, trackerFields...))
		if err != nil {
			return nil, out, err
		}

		byHost := map[string]tracker{}
		for _, row := range got.Answer {
			if len(row) < len(trackerFields) {
				continue
			}
			state := stateOf(number(row[3]), number(row[1]), number(row[2]), number(row[4]) != 0)

			// a download's trackers at one host count it once there, and fail it there only when every one of them that is asked failed last
			asked, failing := map[string]bool{}, map[string]bool{}
			var trackers []any
			if list, isList := row[8].([]any); isList {
				trackers = list
			}
			for _, item := range trackers {
				t, isList := item.([]any)
				if !isList || len(t) < 5 {
					continue
				}
				host := trackerAt(text(t[0]))
				if _, seen := failing[host]; !seen {
					failing[host] = true
				}
				if number(t[1]) == 0 {
					continue
				}
				asked[host] = true
				if number(t[2]) == 0 || number(t[3]) < number(t[4]) {
					failing[host] = false
				}
			}
			if len(failing) == 0 {
				failing[""] = false
			}

			for host := range failing {
				k, seen := byHost[host]
				if !seen {
					k = tracker{Tracker: host, ByState: map[string]int{}}
				}
				k.Downloads++
				k.ByState[state]++
				k.SizeBytes += number(row[5])
				k.DoneBytes += number(row[6])
				k.UpTotal += number(row[7])
				if failing[host] && asked[host] && number(row[1]) != 0 {
					k.Failing++
				}
				byHost[host] = k
			}
		}

		all := make([]tracker, 0, len(byHost))
		for _, k := range byHost {
			if k.DoneBytes > 0 {
				k.Ratio = math.Round(float64(k.UpTotal)/float64(k.DoneBytes)*1000) / 1000
			}
			all = append(all, k)
		}
		slices.SortFunc(all, func(a, b tracker) int {
			if (a.Tracker == "") != (b.Tracker == "") {
				return strings.Compare(b.Tracker, a.Tracker)
			}

			return strings.Compare(a.Tracker, b.Tracker)
		})
		out.Trackers, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})
}
