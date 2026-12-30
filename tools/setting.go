package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// settingNames is every setting rTorrent has, by name: a command that reads a value of rTorrent's own and has a .set beside it that changes it, and
// those read another way (ownWay). What is kept on a download, file, peer or tracker is set by the tools for those, and a choke group's by
// command_run, so they are left out.
var settingNames = sync.OnceValue(func() []string {
	commands := map[string]bool{}
	for _, op := range rtorrent.Operations {
		commands[op.Method] = true
	}

	var names []string
	for _, op := range rtorrent.Operations {
		if !op.Read || !commands[op.Method+".set"] || slices.ContainsFunc([]string{"d.", "f.", "p.", "t.", "fi.", "choke_group."}, func(p string) bool { return strings.HasPrefix(op.Method, p) }) {
			continue
		}
		names = append(names, op.Method)
	}
	for name := range ownWay {
		names = append(names, name)
	}
	slices.Sort(names)

	return names
})

// readOwnWay is a setting rTorrent reads another way than by its own name: the command that reads it, and what of its answer is the value.
type readOwnWay struct {
	command string
	pick    func(answer any) any
	// words is a setting set as several words, each its own argument, and read as them joined by commas
	words bool
}

// ownWay are the settings rTorrent reads or sets another way than name and name.set: encryption is set as a word for the handshake and one for the
// rest, and DHT's mode is read from its statistics.
var ownWay = map[string]readOwnWay{
	"protocol.encryption": {command: "protocol.encryption", words: true},
	"dht.mode": {command: "dht.statistics", pick: func(answer any) any {
		if m, ok := answer.(map[string]any); ok {
			return m["dht"]
		}

		return nil
	}},
}

// setting is one of rTorrent's settings and its value.
type setting struct {
	Name  string `json:"name"  jsonschema:"the setting's name, as rTorrent's config and setting_set write it"`
	Value any    `json:"value" jsonschema:"what it is set to: a number or text"`
}

// settings reads each named setting in one request. One an older rTorrent does not have is left out.
func (r *registry) settings(ctx context.Context, names []string) ([]setting, error) {
	requests := make([]rtorrentrpc.Request, len(names))
	values := make([]any, len(names))
	into := make([]any, len(names))
	for i, n := range names {
		requests[i], into[i] = rtorrentrpc.Request{Method: cmp.Or(ownWay[n].command, n), Params: []any{""}}, &values[i]
	}
	errs, err := r.conn.Multicall(ctx, requests, into)
	if err != nil {
		return nil, err
	}

	out := make([]setting, 0, len(names))
	for i, n := range names {
		if lacks(errs[i], requests[i].Method) {
			continue
		}
		if errs[i] != nil {
			return nil, errs[i]
		}
		if pick := ownWay[n].pick; pick != nil {
			values[i] = pick(values[i])
		}
		out = append(out, setting{Name: n, Value: values[i]})
	}

	return out, nil
}

// throttleExists refuses a throttle name rTorrent has no throttle by: it answers -1 for the rate of one it does not have.
func (r *registry) throttleExists(ctx context.Context, name string) error {
	var down, up int64
	if _, err := r.ask(ctx, "", []question{{command: "throttle.down.max", args: []any{name}, into: &down}, {command: "throttle.up.max", args: []any{name}, into: &up}}); err != nil {
		return err
	}
	if down < 0 && up < 0 {
		return fmt.Errorf("rTorrent has no throttle named %q: throttle_set makes one", name)
	}

	return nil
}

func registerSettingTools(r *registry) {
	type settingListIn struct {
		Name string `json:"name,omitempty" jsonschema:"only the settings whose name holds this, such as throttle. or max_peers"`
		mcpregistry.PageIn
	}
	type settingListOut struct {
		Settings []setting `json:"settings" jsonschema:"the settings, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "setting_list",
		Description: "List rTorrent's settings and what each is set to, as its config file writes them: limits on peers and uploads, ports, folders, encryption, DHT, ratios and the rest. Part of a name narrows the list; setting_set changes one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in settingListIn) (*mcp.CallToolResult, settingListOut, error) {
		out := settingListOut{}
		names := slices.DeleteFunc(slices.Clone(settingNames()), func(n string) bool { return !strings.Contains(n, in.Name) })
		// all of them are read, so that a page is of those this rTorrent has
		got, err := r.settings(ctx, names)
		if err != nil {
			return nil, out, err
		}
		out.Settings, out.PageOut = mcpregistry.Page(got, in.PageIn)

		return nil, out, nil
	})

	type settingSetIn struct {
		Name   string `json:"name"              jsonschema:"the setting, as setting_list names it"`
		Value  any    `json:"value"             jsonschema:"what to set it to: a number for a setting that is one, text otherwise, and words joined by commas for one listed so"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	type settingSetOut struct {
		changed
		Before any `json:"before"          jsonschema:"what it was set to"`
		After  any `json:"after,omitempty" jsonschema:"what rTorrent says it is set to now"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "setting_set",
		Description: "Change one of rTorrent's settings, as setting_list names it, until rTorrent restarts: its config file is what it starts with. The answer gives what it was and what rTorrent says it is now. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in settingSetIn) (*mcp.CallToolResult, settingSetOut, error) {
		out := settingSetOut{Changes: []string{}, DryRun: in.DryRun}
		if !slices.Contains(settingNames(), in.Name) {
			return nil, out, fmt.Errorf("rTorrent has no setting %q: setting_list names those it has", in.Name)
		}
		was, err := r.settings(ctx, []string{in.Name})
		if err != nil {
			return nil, out, err
		}
		if len(was) == 0 {
			return nil, out, fmt.Errorf("this rTorrent has no setting %q: it is one a newer release added, and setting_list names those this one has", in.Name)
		}
		out.Before = was[0].Value

		value, err := valueLike(in.Value, out.Before)
		if err != nil {
			return nil, out, fmt.Errorf("%s: %w", in.Name, err)
		}
		args := []any{"", value}
		if ownWay[in.Name].words {
			words := strings.Split(fmt.Sprint(value), ",")
			args = []any{""}
			for i, w := range words {
				words[i] = strings.TrimSpace(w)
				args = append(args, words[i])
			}
			value = strings.Join(words, ",")
		}
		if fmt.Sprint(value) == fmt.Sprint(out.Before) {
			out.noted("%s is %v already", in.Name, out.Before)

			return nil, out, nil
		}
		out.did("would set %s to %v", "set %s to %v", in.Name, value)
		if in.DryRun {
			return nil, out, nil
		}

		if err := r.conn.Call(ctx, in.Name+".set", args, nil); err != nil {
			return nil, settingSetOut{}, fmt.Errorf("%s was not set: %w", in.Name, err)
		}
		now, err := r.settings(ctx, []string{in.Name})
		if err != nil {
			return nil, settingSetOut{}, fmt.Errorf("%s was set, and could not be read back: %w", in.Name, err)
		}
		out.After = now[0].Value

		return nil, out, nil
	})

	type throttleSetIn struct {
		Name   string `json:"name,omitempty"    jsonschema:"a named throttle, which download_edit puts downloads under; empty for the limit on all of rTorrent"`
		Down   *int64 `json:"down,omitempty"    jsonschema:"the most to fetch a second, in bytes; 0 for no limit"`
		Up     *int64 `json:"up,omitempty"      jsonschema:"the most to send a second, in bytes; 0 for no limit"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "throttle_set",
		Description: "Limit how fast rTorrent fetches and sends, in bytes a second: all of it together, or a named throttle that download_edit puts downloads under, which is made when it is not there. 0 is no limit. A named throttle is kept to whole KB. It lasts until rTorrent restarts. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in throttleSetIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if in.Down == nil && in.Up == nil {
			return nil, out, errors.New("give down, up or both: the most to fetch and to send a second, in bytes")
		}
		whose := "all of rTorrent"
		if in.Name != "" {
			whose = "the throttle " + in.Name
		}

		for _, way := range []struct {
			name  string
			limit *int64
		}{{"down", in.Down}, {"up", in.Up}} {
			if way.limit == nil {
				continue
			}
			if *way.limit < 0 {
				return nil, out, fmt.Errorf("%s is %d: a limit is 0 for none, or a number of bytes a second", way.name, *way.limit)
			}
			said := "no limit"
			if *way.limit > 0 {
				said = sized(*way.limit) + " a second"
			}
			out.did("would limit %s %s to %s", "limited %s %s to %s", whose, way.name, said)
			if in.DryRun {
				continue
			}

			var err error
			if in.Name == "" {
				err = r.conn.Call(ctx, "throttle.global_"+way.name+".max_rate.set", []any{"", *way.limit}, nil)
			} else {
				// a named throttle's rate is given in KB, rounded up so that a limit never comes out as none
				err = r.conn.Call(ctx, "throttle."+way.name, []any{"", in.Name, strconv.FormatInt((*way.limit+1023)/1024, 10)}, nil)
			}
			if err != nil {
				return nil, changed{}, fmt.Errorf("%s %s was not limited: %w", whose, way.name, err)
			}
		}

		return nil, out, nil
	})

	type view struct {
		Name      string `json:"name"      jsonschema:"the view's name, which download_list and download_edit take"`
		Downloads int64  `json:"downloads" jsonschema:"how many downloads are in it"`
	}
	type viewListOut struct {
		Views []view `json:"views" jsonschema:"every view rTorrent has, as it lists them"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "view_list",
		Description: "List rTorrent's views, the named lists of downloads it keeps: main, which holds every one, those it keeps by state, and those its config or view_add made. Each says how many downloads are in it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, viewListOut, error) {
		out := viewListOut{}
		names, err := r.rt.ViewList(ctx, "", nil)
		if err != nil {
			return nil, out, err
		}

		sizes := make([]int64, len(names.Answer))
		asks := make([]question, len(names.Answer))
		for i, n := range names.Answer {
			asks[i] = question{command: "view.size", args: []any{n}, into: &sizes[i]}
		}
		if _, err := r.ask(ctx, "", asks); err != nil {
			return nil, out, err
		}
		for i, n := range names.Answer {
			out.Views = append(out.Views, view{Name: n, Downloads: sizes[i]})
		}

		return nil, out, nil
	})

	type viewAddIn struct {
		Name   string `json:"name"              jsonschema:"the new view's name"`
		Filter string `json:"filter,omitempty"  jsonschema:"which downloads rTorrent keeps in it, as its config writes a filter, such as d.complete= ; without one a view holds what download_edit puts in it"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be made, and make nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "view_add",
		Description: "Make a view: a named list of downloads, holding what download_edit puts in it, or with a filter what rTorrent keeps there itself. What download_edit puts in a view is kept in rTorrent's session; the view itself lasts until rTorrent restarts unless its config makes it too. dry_run says what would be made.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in viewAddIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if in.Name == "" || strings.ContainsAny(in.Name, ", \t\n") {
			return nil, out, fmt.Errorf("%q is not a view's name: one is a word, with no space or comma", in.Name)
		}
		have, err := r.rt.ViewList(ctx, "", nil)
		if err != nil {
			return nil, out, err
		}
		if slices.Contains(have.Answer, in.Name) {
			out.noted("rTorrent has a view %s already", in.Name)

			return nil, out, nil
		}

		out.did("would make the view %s", "made the view %s", in.Name)
		if in.Filter != "" {
			out.did("would keep in it the downloads %s answers true for", "kept in it the downloads %s answers true for", in.Filter)
		}
		if in.DryRun {
			return nil, out, nil
		}
		// a view without a filter holds what download_edit puts in it, kept in each download's session; a new view holds every download until it is
		// filtered, so it is filtered at once
		keep := call{"view.persistent", []any{in.Name}}
		if in.Filter != "" {
			keep = call{"view.filter", []any{in.Name, in.Filter}}
		}
		steps := []call{{"view.add", []any{in.Name}}, keep, {"view.filter_all", []any{in.Name}}}
		for _, s := range steps {
			if err := r.conn.Call(ctx, s.command, append([]any{""}, s.args...), nil); err != nil {
				return nil, changed{}, fmt.Errorf("the view %s was not made as asked: %w", in.Name, err)
			}
		}

		return nil, out, nil
	})

	type sessionSaveIn struct {
		DryRun bool `json:"dry_run,omitempty" jsonschema:"say what would be saved, and save nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "session_save",
		Description: "Have rTorrent save each download's state to its session folder now, rather than when it next would, so that a restart or a crash loses nothing done since. dry_run says what would be saved.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionSaveIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		var folder string
		if _, err := r.ask(ctx, "", []question{{command: "session.path", into: &folder}}); err != nil {
			return nil, out, err
		}
		if folder == "" {
			return nil, out, errors.New("rTorrent keeps no session: its config sets no session.path, so there is nowhere to save to")
		}

		out.did("would save every download's state to %s", "saved every download's state to %s", folder)
		if in.DryRun {
			return nil, out, nil
		}
		if err := r.conn.Call(ctx, "session.save", []any{""}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("the session was not saved: %w", err)
		}

		return nil, out, nil
	})
}

// ratioLimits are the limits rTorrent's seeding ratio group stops downloads at, as it keeps them: ratios in hundredths.
type ratioLimits struct {
	min, max, upload int64
	view             string
}

// ratioOf reads the limits the seeding ratio group stops downloads at.
func (r *registry) ratioOf(ctx context.Context) (ratioLimits, error) {
	var l ratioLimits
	_, err := r.ask(ctx, "", []question{{command: "group.seeding.ratio.min", into: &l.min}, {command: "group.seeding.ratio.max", into: &l.max}, {command: "group.seeding.ratio.upload", into: &l.upload}, {command: "group.seeding.view", into: &l.view}})

	return l, err
}

// ratioText is a ratio rTorrent keeps in hundredths, as the tools say one.
func ratioText(hundredths int64) string {
	return strconv.FormatFloat(float64(hundredths)/100, 'f', -1, 64)
}

func registerRatioTools(r *registry) {
	type ratioSetIn struct {
		Stop      *bool    `json:"stop,omitempty"             jsonschema:"true has rTorrent stop downloads seeding once they reach the limits, false has it leave them; rTorrent cannot say which it does now"`
		MinRatio  *float64 `json:"min_ratio,omitempty"        jsonschema:"the ratio a download stops at once it has sent min_upload_bytes too, such as 2 for twice what it fetched"`
		MaxRatio  *float64 `json:"max_ratio,omitempty"        jsonschema:"the ratio a download stops at whatever it has sent; 0 for none"`
		MinUpload *int64   `json:"min_upload_bytes,omitempty" jsonschema:"what a download must have sent before min_ratio stops it"`
		View      string   `json:"view,omitempty"             jsonschema:"the view whose downloads it stops, as view_list names them; seeding holds every download seeding"`
		DryRun    bool     `json:"dry_run,omitempty"          jsonschema:"say what would change, and change nothing"`
	}
	type ratioSetOut struct {
		changed
		MinRatio  float64 `json:"min_ratio"        jsonschema:"the ratio a download stops at once it has sent min_upload_bytes"`
		MaxRatio  float64 `json:"max_ratio"        jsonschema:"the ratio it stops at whatever it has sent; 0 for none"`
		MinUpload int64   `json:"min_upload_bytes" jsonschema:"what it must have sent before min_ratio stops it"`
		View      string  `json:"view"             jsonschema:"the view whose downloads are stopped"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "ratio_set",
		Description: "Have rTorrent stop downloads seeding once they have sent enough: at min_ratio once they have sent min_upload_bytes, or at max_ratio whatever they have sent. stop turns it on or off; a download it stops has its files closed. It lasts until rTorrent restarts. The answer gives the limits as they are after. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ratioSetIn) (*mcp.CallToolResult, ratioSetOut, error) {
		out := ratioSetOut{Changes: []string{}, DryRun: in.DryRun}
		if in.Stop == nil && in.MinRatio == nil && in.MaxRatio == nil && in.MinUpload == nil && in.View == "" {
			return nil, out, errors.New("give stop, min_ratio, max_ratio, min_upload_bytes or view: what to change of when rTorrent stops downloads seeding")
		}
		was, err := r.ratioOf(ctx)
		if err != nil {
			return nil, out, err
		}

		now := was
		for _, ratio := range []struct {
			name  string
			given *float64
			into  *int64
		}{{"min_ratio", in.MinRatio, &now.min}, {"max_ratio", in.MaxRatio, &now.max}} {
			if ratio.given == nil {
				continue
			}
			if *ratio.given < 0 || math.IsInf(*ratio.given, 0) || math.IsNaN(*ratio.given) {
				return nil, out, fmt.Errorf("%s is %v: a ratio is 0 or more, such as 2 for twice what was fetched", ratio.name, *ratio.given)
			}
			*ratio.into = int64(math.Round(*ratio.given * 100))
		}
		if in.MinUpload != nil {
			if *in.MinUpload < 0 {
				return nil, out, fmt.Errorf("min_upload_bytes is %d: it is 0 or more", *in.MinUpload)
			}
			now.upload = *in.MinUpload
		}
		if in.View != "" {
			views, err := r.rt.ViewList(ctx, "", nil)
			if err != nil {
				return nil, out, err
			}
			if !slices.Contains(views.Answer, in.View) {
				return nil, out, fmt.Errorf("rTorrent has no view %q: view_list names those it has", in.View)
			}
			now.view = in.View
		}

		var steps []call
		if now.min != was.min {
			out.did("would stop downloads at a ratio of %s, not %s, once they have sent enough", "stopped downloads at a ratio of %s, not %s, once they have sent enough", ratioText(now.min), ratioText(was.min))
			steps = append(steps, call{"group.seeding.ratio.min.set", []any{now.min}})
		}
		if now.max != was.max {
			out.did("would stop downloads at a ratio of %s whatever they have sent, not %s", "stopped downloads at a ratio of %s whatever they have sent, not %s", ratioText(now.max), ratioText(was.max))
			steps = append(steps, call{"group.seeding.ratio.max.set", []any{now.max}})
		}
		if now.upload != was.upload {
			out.did("would have downloads send %s, not %s, before the ratio stops them", "had downloads send %s, not %s, before the ratio stops them", sized(now.upload), sized(was.upload))
			steps = append(steps, call{"group.seeding.ratio.upload.set", []any{now.upload}})
		}
		if now.view != was.view {
			out.did("would stop the downloads in the view %s, not %s", "stopped the downloads in the view %s, not %s", now.view, was.view)
			steps = append(steps, call{"group.seeding.view.set", []any{now.view}})
		}
		if stop := in.Stop; stop != nil && *stop {
			out.did("would have rTorrent stop downloads that reach the limits", "had rTorrent stop downloads that reach the limits")
			steps = append(steps, call{"group.seeding.ratio.enable", nil})
		} else if stop != nil {
			out.did("would have rTorrent leave downloads seeding whatever they send", "had rTorrent leave downloads seeding whatever they send")
			steps = append(steps, call{"group.seeding.ratio.disable", nil})
		}
		out.MinRatio, out.MaxRatio, out.MinUpload, out.View = float64(now.min)/100, float64(now.max)/100, now.upload, now.view
		if len(steps) == 0 {
			out.noted("the limits are as given already")
		}
		if in.DryRun {
			return nil, out, nil
		}

		for _, s := range steps {
			if err := r.conn.Call(ctx, s.command, append([]any{""}, s.args...), nil); err != nil {
				return nil, ratioSetOut{}, fmt.Errorf("the ratio was not set as asked: %w", err)
			}
		}

		return nil, out, nil
	})
}

// valueLike is a value given for a setting, as the kind of value the setting holds: a number for one that is a number, text otherwise.
func valueLike(given, now any) (any, error) {
	if _, isNumber := now.(float64); !isNumber {
		switch v := given.(type) {
		case string:
			return v, nil
		case float64, bool:
			return fmt.Sprint(v), nil
		}

		return nil, fmt.Errorf("it holds text, and %v is not", given)
	}

	switch v := given.(type) {
	case float64:
		if v != float64(int64(v)) {
			return nil, fmt.Errorf("%v is not a whole number, and rTorrent takes no other", v)
		}

		return int64(v), nil
	case bool:
		if v {
			return int64(1), nil
		}

		return int64(0), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("it holds a number, and %q is not one", v)
		}

		return n, nil
	case json.Number:
		return v.Int64()
	}

	return nil, fmt.Errorf("it holds a number, and %v is not one", given)
}
