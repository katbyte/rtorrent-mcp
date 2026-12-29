package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/katbyte/go-kt/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerServerTools(r *registry) {
	// serverInfoOut names this binary's build beside rTorrent's version, because an MCP client keeps the binary it started with, and that is the one
	// that goes stale unnoticed.
	type serverInfoOut struct {
		RTorrentMCPVersion string `json:"rtorrent_mcp_version"      jsonschema:"the build of this MCP server answering, e.g. v0.1.0+4@g8909c7c: the tag, the commits since it, and the commit"`
		Address            string `json:"address"                   jsonschema:"where rTorrent is reached"`
		Version            string `json:"version"                   jsonschema:"the rTorrent release it runs, e.g. 0.16.31"`
		Library            string `json:"libtorrent_version"        jsonschema:"the libtorrent release under it"`
		APIVersion         string `json:"api_version,omitempty"     jsonschema:"the version of rTorrent's own commands, which a client such as ruTorrent checks"`
		Hostname           string `json:"hostname,omitempty"        jsonschema:"the name of the machine it runs on"`
		PID                int64  `json:"pid,omitempty"             jsonschema:"its process id there"`
		Time               string `json:"time,omitempty"            jsonschema:"the time on that machine, in RFC 3339: far from the time here, it is a clock that is wrong"`
		DownloadFolder     string `json:"download_folder,omitempty" jsonschema:"where a download goes when it is given nowhere else"`
		SessionFolder      string `json:"session_folder,omitempty"  jsonschema:"where rTorrent keeps what it needs to start again where it was"`
		ListenPort         int64  `json:"listen_port,omitempty"     jsonschema:"the port peers reach it on"`
		Downloads          int64  `json:"downloads"                 jsonschema:"how many downloads it holds"`
		DownRate           int64  `json:"down_rate"                 jsonschema:"bytes a second coming in now, all downloads together"`
		UpRate             int64  `json:"up_rate"                   jsonschema:"bytes a second going out now"`
		DownLimit          int64  `json:"down_limit,omitempty"      jsonschema:"the most it fetches a second, all downloads together; absent for no limit"`
		UpLimit            int64  `json:"up_limit,omitempty"        jsonschema:"the most it sends a second; absent for no limit"`
		DownTotal          int64  `json:"downloaded_bytes"          jsonschema:"bytes fetched since it started"`
		UpTotal            int64  `json:"uploaded_bytes"            jsonschema:"bytes sent since it started"`
		Note               string `json:"note,omitempty"            jsonschema:"what a caller should know before going further, when there is something"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_info",
		Description: "Check rTorrent answers and say what it is: its version and libtorrent's, the machine it runs on, where it keeps downloads, how many it holds, and how fast it is fetching and sending. Also names this MCP server's own build. An rTorrent that cannot be reached, or a login the web server in front of it refuses, is an error that says which. Start here.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, serverInfoOut, error) {
		out := serverInfoOut{RTorrentMCPVersion: version.Version, Address: r.conn.Address}

		if _, err := r.ask(ctx, "", []question{{command: "system.client_version", into: &out.Version}, {command: "system.library_version", into: &out.Library}}); err != nil {
			return nil, out, fmt.Errorf("the rTorrent at %s could not be asked its version: %w", out.Address, err)
		}

		// the rest rTorrent tells only a caller it trusts; one it does not trust is told what it will say
		var now int64
		asks := []question{
			{command: "system.api_version", into: &out.APIVersion},
			{command: "system.hostname", into: &out.Hostname},
			{command: "system.pid", into: &out.PID},
			{command: "system.time", into: &now},
			{command: "directory.default", into: &out.DownloadFolder},
			{command: "session.path", into: &out.SessionFolder},
			{command: "network.listen.port", into: &out.ListenPort},
			{command: "view.size", args: []any{"main"}, into: &out.Downloads},
			{command: "throttle.global_down.rate", into: &out.DownRate},
			{command: "throttle.global_up.rate", into: &out.UpRate},
			{command: "throttle.global_down.max_rate", into: &out.DownLimit},
			{command: "throttle.global_up.max_rate", into: &out.UpLimit},
			{command: "throttle.global_down.total", into: &out.DownTotal},
			{command: "throttle.global_up.total", into: &out.UpTotal},
		}
		for i := range asks {
			asks[i].optional = true
		}
		left, err := r.ask(ctx, "", asks)
		if err != nil {
			return nil, out, err
		}
		out.Time = when(now)

		if len(left) > 0 {
			out.Note = "rTorrent would not answer " + strings.Join(left, ", ") + ": it takes this caller as one it does not trust, so it runs only what it marks safe"
		}

		return nil, out, nil
	})
}
