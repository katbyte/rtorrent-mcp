package tools

import (
	"context"
	"fmt"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// commandReads is every command rTorrent offers over RPC, by name, with whether it only reads.
func commandReads() map[string]bool {
	reads := make(map[string]bool, len(rtorrent.Operations))
	for _, op := range rtorrent.Operations {
		reads[op.Method] = op.Read
	}

	return reads
}

// commandIn is what command_read and command_run take: a command, what it is run on, and what it is given.
type commandIn struct {
	Command   string `json:"command"             jsonschema:"the command, as rTorrent names it: d.name, throttle.global_down.max_rate, view.size"`
	Target    string `json:"target,omitempty"    jsonschema:"what it is run on: a download's hash, a file, tracker or peer of one as hash:f0, hash:t0 or hash:p and the peer's id, or nothing"`
	Arguments []any  `json:"arguments,omitempty" jsonschema:"what it is given after the target, each a number or text, in order"`
}

// commandOut is what a command answered.
type commandOut struct {
	Answer any `json:"answer" jsonschema:"what rTorrent answered, as it gave it"`
}

func registerCommandTools(r *registry) {
	type commandListIn struct {
		Name      string `json:"name,omitempty"       jsonschema:"only the commands whose name holds this, such as d.custom or .max_rate"`
		ReadsOnly bool   `json:"reads_only,omitempty" jsonschema:"only the commands that change nothing, which command_read runs"`
		mcpregistry.PageIn
	}
	type command struct {
		Name  string `json:"name"  jsonschema:"the command, as command_read and command_run take it"`
		Reads bool   `json:"reads" jsonschema:"whether it changes nothing, so command_read runs it"`
	}
	type commandListOut struct {
		Commands []command `json:"commands" jsonschema:"the commands, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "command_list",
		Description: "List the commands rTorrent offers over RPC, as read from its source, by name: which change nothing, for command_read, and which change something, for command_run. Part of a name narrows the list. For what no other tool does.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in commandListIn) (*mcp.CallToolResult, commandListOut, error) {
		out := commandListOut{}
		var all []command
		for _, op := range rtorrent.Operations {
			if strings.Contains(op.Method, in.Name) && (op.Read || !in.ReadsOnly) {
				all = append(all, command{Name: op.Method, Reads: op.Read})
			}
		}
		out.Commands, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "command_read",
		Description: "Run any rTorrent command that changes nothing, as command_list names it, on what target names and with the arguments given, and answer what rTorrent says. For what no other tool reads.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in commandIn) (*mcp.CallToolResult, commandOut, error) {
		out := commandOut{}
		reads, offered := commandReads()[in.Command]
		switch {
		case !offered:
			return nil, out, fmt.Errorf("rTorrent offers no command %q over RPC: command_list names those it does", in.Command)
		case !reads:
			return nil, out, fmt.Errorf("%s changes something, so command_read does not run it: command_run does", in.Command)
		}
		if err := r.conn.Call(ctx, in.Command, append([]any{in.Target}, in.Arguments...), &out.Answer); err != nil {
			return nil, out, err
		}

		return nil, out, nil
	})

	type commandRunIn struct {
		commandIn
		Confirm bool `json:"confirm,omitempty" jsonschema:"run it: without this nothing is run, and the answer says what would be"`
	}
	type commandRunOut struct {
		commandOut
		Ran  bool   `json:"ran"            jsonschema:"whether it was run: without confirm it is not"`
		Note string `json:"note,omitempty" jsonschema:"what was not done, and why"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "command_run",
		Description: "Run any rTorrent command, as command_list names it, on what target names and with the arguments given, and answer what rTorrent says. It can do what rTorrent can, from removing a download to running a program on its machine, so it loads only with --enable-delete, and runs nothing without confirm. Use another tool where one does the job.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in commandRunIn) (*mcp.CallToolResult, commandRunOut, error) {
		out := commandRunOut{}
		if _, offered := commandReads()[in.Command]; !offered {
			return nil, out, fmt.Errorf("rTorrent offers no command %q over RPC: command_list names those it does", in.Command)
		}
		if !in.Confirm {
			out.Note = fmt.Sprintf("nothing was run: call again with confirm to run %s on %q with %v", in.Command, in.Target, in.Arguments)

			return nil, out, nil
		}
		if err := r.conn.Call(ctx, in.Command, append([]any{in.Target}, in.Arguments...), &out.Answer); err != nil {
			return nil, out, err
		}
		out.Ran = true

		return nil, out, nil
	})
}
