package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// events are the moments rTorrent runs actions at, as its config names them: a download added, opened, started, finished, removed and the rest, and
// rTorrent itself started and stopping.
var events = []string{
	"event.download.inserted", "event.download.inserted_new", "event.download.inserted_session", "event.download.erased", "event.download.opened", "event.download.closed",
	"event.download.resumed", "event.download.paused", "event.download.finished", "event.download.hash_queued", "event.download.hash_removed", "event.download.hash_done",
	"event.download.hash_failed", "event.download.hash_final_failed", "event.system.startup_done", "event.system.shutdown",
}

// eventOf is an event as a tool was given it: its whole name, or what follows event.download., such as finished.
func eventOf(given string) (string, error) {
	for _, e := range events {
		if given == e || "event."+given == e || "event.download."+given == e {
			return e, nil
		}
	}

	return "", fmt.Errorf("rTorrent has no event %q: it has %s", given, strings.Join(events, ", "))
}

// builtin is whether an action is named as rTorrent names its own: !, ~ or a digit and _ first.
func builtin(name string) bool {
	return strings.HasPrefix(name, "!") || strings.HasPrefix(name, "~") || len(name) > 1 && name[0] >= '0' && name[0] <= '9' && name[1] == '_'
}

// action is one thing rTorrent runs on an event.
type action struct {
	Event   string `json:"event"             jsonschema:"the event it runs on"`
	Name    string `json:"name"              jsonschema:"its name, which event_set replaces and event_remove takes away"`
	Command any    `json:"command"           jsonschema:"what it runs, as rTorrent holds it: the text it was given, or for one its config set, the commands it read, each a list of its name and what it is given"`
	Builtin bool   `json:"builtin,omitempty" jsonschema:"named as rTorrent names its own: best left as it is"`
}

// actionsOn is every action on each event, in one request: the events in order, and the actions of each by name.
func (r *registry) actionsOn(ctx context.Context, on []string) ([]action, error) {
	requests := make([]rtorrentrpc.Request, len(on))
	got := make([]map[string]any, len(on))
	into := make([]any, len(on))
	for i, e := range on {
		requests[i], into[i] = rtorrentrpc.Request{Method: "method.get", Params: []any{"", e}}, &got[i]
	}
	errs, err := r.conn.Multicall(ctx, requests, into)
	if err != nil {
		return nil, err
	}

	var out []action
	for i, e := range on {
		if errs[i] != nil {
			return nil, fmt.Errorf("%s: %w", e, errs[i])
		}
		for name, command := range got[i] {
			out = append(out, action{Event: e, Name: name, Command: command, Builtin: builtin(name)})
		}
		slices.SortFunc(out[len(out)-len(got[i]):], func(a, b action) int { return strings.Compare(a.Name, b.Name) })
	}

	return out, nil
}

// actionName refuses a name rTorrent would read as more than one: an action's name is a word.
func actionName(name string) error {
	if name == "" || strings.ContainsAny(name, ", \t\n\"") {
		return fmt.Errorf("%q is not an action's name: one is a word, with no space, comma or quote", name)
	}

	return nil
}

func registerEventTools(r *registry) {
	type eventListIn struct {
		Event string `json:"event,omitempty" jsonschema:"only the actions on this event: its name, or what follows event.download., such as finished"`
		mcpregistry.PageIn
	}
	type eventListOut struct {
		Actions []action `json:"actions" jsonschema:"each action, by event and then name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "event_list",
		Description: "List what rTorrent runs by itself when something happens to a download, such as moving its data when it finishes, and when rTorrent starts or stops: each event's actions, by name. Those its config set and those event_set set alike.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in eventListIn) (*mcp.CallToolResult, eventListOut, error) {
		out := eventListOut{}
		on := events
		if in.Event != "" {
			e, err := eventOf(in.Event)
			if err != nil {
				return nil, out, err
			}
			on = []string{e}
		}
		all, err := r.actionsOn(ctx, on)
		if err != nil {
			return nil, out, err
		}
		out.Actions, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type eventSetIn struct {
		Event   string `json:"event"             jsonschema:"the event: its name, or what follows event.download., such as finished"`
		Name    string `json:"name"              jsonschema:"the action's name: one by this name on the event is replaced"`
		Command string `json:"command"           jsonschema:"what to run, as rTorrent's config writes it, such as d.custom1.set=done ; run on the download for a download's event"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"set it: without this nothing is set, and the answer says what would be"`
	}
	type eventSetOut struct {
		Set      bool   `json:"set"                jsonschema:"whether it was set: without confirm it is not"`
		Replaces any    `json:"replaces,omitempty" jsonschema:"the action of that name it replaces, as rTorrent held it"`
		Note     string `json:"note,omitempty"     jsonschema:"what was not done, and why"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "event_set",
		Description: "Have rTorrent run a command by itself each time an event happens, such as d.custom1.set=done when a download finishes, until it restarts. A command can do what rTorrent can, even run a program on its machine, so it loads only with --enable-delete, and sets nothing without confirm.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in eventSetIn) (*mcp.CallToolResult, eventSetOut, error) {
		out := eventSetOut{}
		e, err := eventOf(in.Event)
		if err != nil {
			return nil, out, err
		}
		if err := actionName(in.Name); err != nil {
			return nil, out, err
		}
		if strings.TrimSpace(in.Command) == "" {
			return nil, out, errors.New("no command was given: event_remove takes an action away")
		}
		had, err := r.actionsOn(ctx, []string{e})
		if err != nil {
			return nil, out, err
		}
		if i := slices.IndexFunc(had, func(a action) bool { return a.Name == in.Name }); i >= 0 {
			out.Replaces = had[i].Command
		}
		if !in.Confirm {
			out.Note = fmt.Sprintf("nothing was set: call again with confirm to run %q on %s as %s", in.Command, e, in.Name)

			return nil, out, nil
		}

		if err := r.conn.Call(ctx, "method.set_key", []any{"", e, in.Name, in.Command}, nil); err != nil {
			return nil, eventSetOut{}, fmt.Errorf("the action was not set: %w", err)
		}
		out.Set = true

		return nil, out, nil
	})

	type eventRemoveIn struct {
		Event  string `json:"event"             jsonschema:"the event: its name, or what follows event.download., such as finished"`
		Name   string `json:"name"              jsonschema:"the action's name, as event_list gives it"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be taken away, and take nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "event_remove",
		Description: "Have rTorrent stop running one action on an event, as event_list names it, until it restarts: its config sets it again then. dry_run says what would be taken away.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in eventRemoveIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		e, err := eventOf(in.Event)
		if err != nil {
			return nil, out, err
		}
		had, err := r.actionsOn(ctx, []string{e})
		if err != nil {
			return nil, out, err
		}
		if !slices.ContainsFunc(had, func(a action) bool { return a.Name == in.Name }) {
			out.noted("%s has no action named %q: event_list names those it has", e, in.Name)

			return nil, out, nil
		}

		out.did("would stop running %s on %s", "stopped running %s on %s", in.Name, e)
		if in.DryRun {
			return nil, out, nil
		}
		if err := r.conn.Call(ctx, "method.set_key", []any{"", e, in.Name}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("the action was not taken away: %w", err)
		}

		return nil, out, nil
	})
}
