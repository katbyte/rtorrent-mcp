// Package tools defines the MCP tools rtorrent-mcp serves, split by what they act on (server.go, download.go, file.go and the rest). Tools are named
// resource first (server_*, download_*, file_*) so they group by what they act on.
//
// Every tool is registered through add with a kind: read tools never change what rTorrent holds, write tools do and are only registered with
// --enable-write, and delete tools remove what cannot be put back and are only registered with --enable-delete as well. --ask beside them has each
// call of one wait for the person at the client to say yes. --toolsets picks the groups a session needs, and --allow-tools and --deny-tools narrow
// them further.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options controls which tools are registered.
type Options struct {
	// EnableWrite registers the tools that change something. Off unless the operator opts in: with nothing said, a session can only read.
	EnableWrite bool
	// EnableDelete registers the tools that delete. A delete is a change, so it needs EnableWrite too, and is refused without it rather than quietly
	// registering nothing.
	EnableDelete bool
	// Ask has each call of a write or delete tool wait for the person at the client to say yes. It registers none, so it needs EnableWrite; a client
	// that cannot ask its user is refused the call.
	Ask bool
	// Toolsets, when set, limits registration to the named groups (see Toolsets). Core is always included, so a set can be asked for on its own.
	// Allow adds to them and Deny takes away.
	Toolsets []string
	// Allow asks for tools by name: exact names, a pattern with one "*" at either end (download_*, *_list), or the essential preset. Beside Toolsets
	// it adds to them; on its own it is only the tools it names. It lets nothing past EnableWrite or EnableDelete.
	Allow []string
	// Deny takes matching tools out of whatever Toolsets and Allow asked for: it is how a toolset is narrowed.
	Deny []string

	// addWait is how long download_add waits for what it gave rTorrent to show as a download; zero is a while, as a test shortens it
	addWait time.Duration
}

// Toolsets group the tools by the job someone is doing, so a client loads the part it needs and not all of them: every tool's definition is spent
// from a client's context before anyone asks a question.
//
// "all" is every tool, which is what the package registers when no toolset is asked for; the binary defaults to core and audit instead (see
// cli.DefaultToolsets).
// --toolsets also takes a resource family, every tool with that prefix ("download" for download_*), read off the tools themselves.
//
// Every tool belongs to exactly one set (TestEveryToolIsInExactlyOneToolset proves it), and core comes along with whatever else is asked for.
var Toolsets = map[string][]string{
	// enough to know which rTorrent this is, what it holds and how each download is doing: the base every other set assumes
	mcpregistry.Core: {
		"server_info", "download_list", "download_get", "file_list", "label_list",
	},
	// what is wrong, found by code and reported, never put right
	"audit": {
		"audit_all", "audit_downloads", "audit_trackers", "audit_space", "audit_seeding", "audit_paths", "audit_orphans", "audit_duplicates", "audit_settings",
	},
	// downloads added, started, stopped, checked, changed, moved and removed, which of their files are fetched, and data no download owns deleted
	"downloads": {
		"download_add", "download_start", "download_stop", "download_pause", "download_resume", "download_check", "download_edit", "download_move", "download_remove", "orphan_remove", "file_edit",
	},
	// the trackers and peers of the downloads, and the addresses rTorrent takes peers from
	"trackers": {
		"tracker_list", "tracker_add", "tracker_edit", "tracker_announce", "peer_add", "peer_edit", "ipfilter_list", "ipfilter_add",
	},
	// rTorrent's own settings, its speed limits, ratio and views, and its session saved
	"settings": {
		"setting_list", "setting_set", "throttle_set", "ratio_set", "view_list", "view_add", "session_save",
	},
	// what rTorrent does by itself: on each event of a download's, and on a timer
	"automation": {
		"event_list", "event_set", "event_remove", "schedule_add", "schedule_remove",
	},
	// any command rTorrent offers, for what no other tool does
	"commands": {
		"command_list", "command_read", "command_run",
	},
}

// ToolsetOrder is the order a listing shows the sets in: the base first.
var ToolsetOrder = []string{mcpregistry.Core, "audit", "downloads", "trackers", "settings", "automation", "commands"}

// EssentialTools is the preset --allow-tools essential asks for: enough to know which rTorrent this is, what it holds and what is wrong.
var EssentialTools = []string{"server_info", "download_list", "download_get", "audit_all"}

// The kinds a tool is added with, in go-kt's registry's terms: a read tool never changes what rTorrent holds, a write tool does, and a delete tool
// removes what cannot be put back.
const (
	readTool   = mcpregistry.Read
	writeTool  = mcpregistry.Write
	deleteTool = mcpregistry.Delete
)

// registry is this application's tools and what they share. Which of them a session gets, and what each tells a client about itself, is go-kt's
// registry's work, so the allow and deny patterns are checked against every tool before any is registered.
type registry struct {
	// conn is the connection to the one rTorrent this process works on, and rt the generated client over it
	conn *rtorrentrpc.Conn
	rt   rtorrent.Client
	opts Options
	// tools holds every tool queued, made when the first is (see queued)
	tools *mcpregistry.Registry
	// errorLog is where a handler's panic is logged; nil is the process's log
	errorLog func(format string, args ...any)

	// noTrackerMessage is set once this rTorrent is found to have no command for what a tracker last said, so it is asked for only once
	noTrackerMessage atomic.Bool
	// magnets are the names magnet links gave the downloads whose torrents had not come, by hash, kept so each link is read once
	magnets sync.Map
}

// toolHints are what a write tool tells a client about itself beyond its kind: additive when it only ever adds, idempotent when calling it again
// with the same arguments changes nothing more. Every write tool has an entry, decided on its own; one missing is marked destructive, and fails
// TestEveryWriteToolIsHinted. Risk is what is at stake, told to the person --ask asks, where go-kt's own line would say too little or too much; it
// shares the question's first line with the server and the tool, so it is short.
var toolHints = map[string]mcpregistry.Hints{
	"download_add": {Additive: true},
	// a stopped or paused download seeds no more until it is started again, which a private tracker counts against it
	"download_start":   {Idempotent: true, Risk: "It fetches and seeds as rTorrent is set to."},
	"download_stop":    {Idempotent: true, Risk: "It stops seeding until it is started again."},
	"download_pause":   {Idempotent: true, Risk: "It stops seeding until it is resumed."},
	"download_resume":  {Idempotent: true, Risk: "It fetches and seeds as rTorrent is set to."},
	"download_check":   {Idempotent: true, Risk: "It only reads the data; what does not match is fetched again."},
	"download_edit":    {Idempotent: true, Risk: "It changes what rTorrent keeps of the download, not its data."},
	"download_move":    {Idempotent: true}, // says more for each call (beforeAsk)
	"file_edit":        {Idempotent: true, Risk: "It changes which files are fetched; none is deleted."},
	"tracker_add":      {Additive: true, Idempotent: true},
	"tracker_edit":     {Idempotent: true, Risk: "It turns a tracker off or on; none is removed."},
	"tracker_announce": {Idempotent: true, Risk: "It only asks the trackers for peers."},
	"peer_add":         {Additive: true, Idempotent: true},
	"peer_edit":        {Idempotent: true}, // says more for each call (beforeAsk)
	"setting_set":      {Idempotent: true, Risk: "It lasts until rTorrent restarts."},
	"throttle_set":     {Idempotent: true, Risk: "It lasts until rTorrent restarts."},
	"ratio_set":        {Idempotent: true, Risk: "Downloads that reach the limits stop seeding, until rTorrent restarts."},
	"view_add":         {Additive: true, Idempotent: true},
	"session_save":     {Idempotent: true, Risk: "It only writes rTorrent's own session files."},
	"ipfilter_add":     {Additive: true, Idempotent: true, Risk: "Nothing can be taken off the filter until rTorrent restarts."},
	"event_remove":     {Idempotent: true, Risk: "It lasts until rTorrent restarts."},
	"schedule_add":     {Idempotent: true}, // says more for each call (beforeAsk)
	"schedule_remove":  {Idempotent: true, Risk: "It lasts until rTorrent restarts, or the job is added again."},

	// what is at stake in a delete, where it is more than go-kt's "It deletes."
	"download_remove": {Risk: "With delete_data, its data goes too, for good."}, // says more for each call (beforeAsk)
	"command_run":     {Risk: "It can do anything rTorrent can, even run a program on its machine."},
	"event_set":       {Risk: "It runs on every such event, and can do anything rTorrent can, even run a program on its machine."},
}

// beforeAsk are the tools whose risk lies in how they are called, each telling what is at stake in the one call the person is asked about.
var beforeAsk = map[string]func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error){
	"download_remove": riskOf(func(args map[string]any) string {
		if gone, given := args["delete_data"].(bool); given && gone {
			return "Its data goes too, for good."
		}

		return "Its data stays where it is."
	}),
	"download_move": riskOf(func(args map[string]any) string {
		if moves, given := args["move_data"].(bool); given && !moves {
			return "No data moves; rTorrent is only told where it is."
		}

		return "Its data moves, and it stops while it does."
	}),
	"schedule_add": riskOf(func(args map[string]any) string {
		if args["job"] == lowSpaceJob {
			return "Downloads fetching where space runs low are stopped, until rTorrent restarts."
		}

		return "Each .torrent put in the folder is loaded, until rTorrent restarts."
	}),
	"peer_edit": riskOf(func(args map[string]any) string {
		switch args["action"] {
		case "ban":
			return "The peer is cut off and not taken again for that download."
		case "disconnect":
			return "The peer is cut off, and may connect again."
		case "unban":
			return "The peer may connect again."
		}

		return "It only changes whether anything is sent to the peer."
	}),
}

// riskOf is a BeforeAsk that tells what is at stake in one call by its arguments, which go-kt has checked are ones the tool takes; an empty answer
// keeps the tool's own line.
func riskOf(risk func(args map[string]any) string) func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	return func(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
		var in map[string]any
		if err := json.Unmarshal(call.Arguments, &in); err == nil {
			if said := risk(in); said != "" {
				call.Risk = said
			}
		}

		return call, nil
	}
}

// queued is every tool queued so far, in go-kt's registry, which is made when the first tool is.
func (r *registry) queued() *mcpregistry.Registry {
	if r.tools == nil {
		r.tools = mcpregistry.New(mcpregistry.Config{
			Toolsets:       Toolsets,
			Essential:      EssentialTools,
			Hints:          toolHints,
			LogError:       r.errorLog,
			CleanAnswers:   answerLength,
			LeaveAsIs:      handles,
			BlankAddresses: serverSaid,
			// a call that only says what it would do changes nothing, so --ask does not put it to the person
			DryRun:    "dry_run",
			Confirm:   "confirm",
			BeforeAsk: beforeAsk,
			// a tool's schemas are built when it is first called, as most of what an idle server holds is them; the server is made with
			// server.FixedTools, and the tests build every one
			SchemasOnFirstCall: true,
		})
	}

	return r.tools
}

// add queues a typed tool. go-kt's registry sets its annotations from its kind and hints, turns a panic into an error, and sends an empty list as []
// rather than null, which a client would read as "not fetched".
func add[In, Out any](r *registry, kind mcpregistry.Kind, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	mcpregistry.Add(r.queued(), kind, t, h)
}

// queueTools queues every tool there is; which of them a session gets is decided after.
func queueTools(r *registry) {
	registerServerTools(r)
	registerDownloadTools(r)
	registerFileTools(r)
	registerLabelTools(r)
	registerAuditTools(r)
	registerOrphanTools(r)
	registerDownloadWriteTools(r)
	registerTrackerTools(r)
	registerTrackerListTool(r)
	registerIPFilterTools(r)
	registerSettingTools(r)
	registerRatioTools(r)
	registerEventTools(r)
	registerScheduleTools(r)
	registerCommandTools(r)
}

// check refuses options that contradict each other, as go-kt words it for every server.
func (o *Options) check() error {
	return o.selection().Check("RTORRENT")
}

// selection is the options in go-kt's registry's terms.
func (o *Options) selection() mcpregistry.Selection {
	return mcpregistry.Selection{
		EnableWrite:  o.EnableWrite,
		EnableDelete: o.EnableDelete,
		Ask:          o.Ask,
		Toolsets:     o.Toolsets,
		Allow:        o.Allow,
		Deny:         o.Deny,
	}
}

// RegisterAll adds every tool the options permit to the MCP server and returns the names registered. A toolset or pattern that names no tool is
// refused, so a typo cannot quietly hide one. rTorrent is not called: one that is down is something the tools report, not a reason to have none.
func RegisterAll(server *mcp.Server, conn *rtorrentrpc.Conn, opts Options) ([]string, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, errors.New("no connection to an rTorrent was given")
	}
	r := &registry{conn: conn, rt: rtorrent.Client{Caller: conn}, opts: opts}
	queueTools(r)

	return r.queued().Register(server, opts.selection())
}

// ToolInfo describes a tool the options would register.
type ToolInfo = mcpregistry.Info

// described is every tool queued with no rTorrent behind it, for the answers that need none: registering a tool never calls rTorrent, only calling it
// does.
func described(opts Options) *mcpregistry.Registry {
	r := &registry{conn: &rtorrentrpc.Conn{}, opts: opts}
	queueTools(r)

	return r.queued()
}

// Describe lists the tools the options would register, for `rtorrent-mcp tools`. It needs no rTorrent, and makes the same choice RegisterAll does.
func Describe(opts Options) ([]ToolInfo, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}

	return described(opts).Describe(opts.selection())
}

// ToolsetNames lists the curated toolsets, for help output.
func ToolsetNames() []string {
	return mcpregistry.New(mcpregistry.Config{Toolsets: Toolsets}).ToolsetNames()
}

// FamilyNames lists the resource prefixes --toolsets takes, for help output.
func FamilyNames() []string {
	return described(Options{}).FamilyNames()
}
