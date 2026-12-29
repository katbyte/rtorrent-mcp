package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The jobs schedule_add adds, each of rTorrent's own that a seedbox's config most often runs on a timer.
const (
	watchJob    = "watch"
	lowSpaceJob = "low_space"
)

// quoted is text as rTorrent's config writes a word that may hold a space or a comma. A quote or backslash in it would end it early, so it is refused.
func quoted(what, s string) (string, error) {
	if strings.ContainsAny(s, "\"\\\n\r") {
		return "", fmt.Errorf("%s %q holds a quote, a backslash or a line break, which rTorrent would read as the end of it", what, s)
	}

	return `"` + s + `"`, nil
}

// jobName is the name a job is added by when none is given: a watch by the folder it watches, and the low-space stop by the name rTorrent's own
// example config gives it, so that one added replaces that one.
func jobName(job, folder string) string {
	if job == lowSpaceJob {
		return "low_diskspace"
	}

	base := []byte(strings.ToLower(path.Base(folder)))
	for i, b := range base {
		if (b < 'a' || b > 'z') && (b < '0' || b > '9') {
			base[i] = '_'
		}
	}

	return "watch_" + string(base)
}

func registerScheduleTools(r *registry) {
	type scheduleAddIn struct {
		Job          string `json:"job"                      jsonschema:"watch: load each .torrent put in a folder; low_space: stop downloads fetching where free space falls below min_free_bytes"`
		Name         string `json:"name,omitempty"           jsonschema:"the job's name, which schedule_remove takes: one by this name is replaced. watch_ and the folder's name, or low_diskspace, unless given"`
		Folder       string `json:"folder,omitempty"         jsonschema:"watch: the folder on rTorrent's machine to load .torrent files from"`
		Start        *bool  `json:"start,omitempty"          jsonschema:"watch: start each download it loads; true unless given"`
		Directory    string `json:"directory,omitempty"      jsonschema:"watch: the folder each download keeps its data in; rTorrent's own unless given"`
		Label        string `json:"label,omitempty"          jsonschema:"watch: the label each download is given"`
		MinFree      int64  `json:"min_free_bytes,omitempty" jsonschema:"low_space: the free space below which downloads fetching there are stopped"`
		SpareHigh    bool   `json:"spare_high,omitempty"     jsonschema:"low_space: leave downloads of high priority fetching"`
		EverySeconds int64  `json:"every_seconds,omitempty"  jsonschema:"how often it runs: 10 seconds for a watch and 60 for low_space unless given"`
		DryRun       bool   `json:"dry_run,omitempty"        jsonschema:"say what would be added, and add nothing"`
	}
	type scheduleAddOut struct {
		changed
		Name    string `json:"name"    jsonschema:"the job's name, which schedule_remove takes"`
		Command string `json:"command" jsonschema:"what it runs, as rTorrent's config writes it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "schedule_add",
		Description: "Have rTorrent run a job of its own on a timer, until it restarts: watch loads each .torrent put in a folder, with a label and data folder if given, and low_space stops downloads fetching where free space runs low. A job of the same name is replaced. rTorrent cannot list its jobs. dry_run says what would be added.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in scheduleAddIn) (*mcp.CallToolResult, scheduleAddOut, error) {
		out := scheduleAddOut{Changes: []string{}, DryRun: in.DryRun}
		if in.EverySeconds < 0 {
			return nil, out, fmt.Errorf("every_seconds is %d: a job runs every second or more", in.EverySeconds)
		}

		var every int64
		switch in.Job {
		case watchJob:
			if !path.IsAbs(in.Folder) {
				return nil, out, fmt.Errorf("folder %q is not a folder on rTorrent's machine: give its whole path, from /", in.Folder)
			}
			load := "load.start"
			if in.Start != nil && !*in.Start {
				load = "load.normal"
			}
			files, err := quoted("folder", strings.TrimSuffix(in.Folder, "/")+"/*.torrent")
			if err != nil {
				return nil, out, err
			}
			parts := []string{files}
			for _, then := range []struct{ what, command, value string }{{"directory", "d.directory.set", in.Directory}, {"label", "d.custom1.set", in.Label}} {
				if then.value == "" {
					continue
				}
				if _, err := quoted(then.what, then.value); err != nil {
					return nil, out, err
				}
				// each is a command run on what was loaded, and so a word of its own, with what it is given quoted again inside it
				parts = append(parts, `"`+then.command+`=\"`+then.value+`\""`)
			}
			out.Command = load + "=" + strings.Join(parts, ",")
			every = 10
			out.did("would load each .torrent put in %s", "loaded each .torrent put in %s", in.Folder)
		case lowSpaceJob:
			if in.MinFree <= 0 {
				return nil, out, errors.New("low_space needs min_free_bytes: the free space below which downloads fetching there are stopped")
			}
			stop := "close_low_diskspace"
			if in.SpareHigh {
				stop = "close_low_diskspace.normal"
			}
			out.Command = stop + "=" + strconv.FormatInt(in.MinFree, 10)
			every = 60
			out.did("would stop downloads fetching where less than %s is free", "stopped downloads fetching where less than %s is free", sized(in.MinFree))
		default:
			return nil, out, fmt.Errorf("%q is not a job: watch loads each .torrent put in a folder, and low_space stops downloads where free space runs low", in.Job)
		}
		every = cmp.Or(in.EverySeconds, every)
		out.Name = cmp.Or(in.Name, jobName(in.Job, in.Folder))
		if err := actionName(out.Name); err != nil {
			return nil, out, fmt.Errorf("%w; it names the job", err)
		}
		out.noted("it runs every %d seconds as %s, until rTorrent restarts: schedule_remove takes it away", every, out.Name)
		if in.DryRun {
			return nil, out, nil
		}

		// the first run is a second from now, so a job is seen to work at once
		if err := r.conn.Call(ctx, "schedule", []any{"", out.Name, "1", strconv.FormatInt(every, 10), out.Command}, nil); err != nil {
			return nil, scheduleAddOut{}, fmt.Errorf("the job was not added: %w", err)
		}

		return nil, out, nil
	})

	type scheduleRemoveIn struct {
		Name   string `json:"name"              jsonschema:"the job's name: what schedule_add answered, or the name rTorrent's config gives it, such as low_diskspace"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be taken away, and take nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "schedule_remove",
		Description: "Have rTorrent stop running a job on its timer, by name, until it restarts: one schedule_add added, or one its config runs, such as low_diskspace. rTorrent cannot say whether it had the job. dry_run says what would be taken away.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in scheduleRemoveIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if err := actionName(in.Name); err != nil {
			return nil, out, fmt.Errorf("%w; it names the job", err)
		}

		out.did("would stop the job %s, if rTorrent runs one by that name", "stopped the job %s, if rTorrent ran one by that name", in.Name)
		if in.DryRun {
			return nil, out, nil
		}
		if err := r.conn.Call(ctx, "schedule.remove", []any{"", in.Name}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("the job was not stopped: %w", err)
		}

		return nil, out, nil
	})
}
