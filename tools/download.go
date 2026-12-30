package tools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// download is a download as the tools answer one.
type download struct {
	Hash        string  `json:"hash"               jsonschema:"the download's info hash, which every other tool takes"`
	Name        string  `json:"name"               jsonschema:"its name: the file, or the folder of its files; for a magnet, the name its link gives, or its hash and .meta when the link gives none"`
	Magnet      bool    `json:"magnet,omitempty"   jsonschema:"whether it is a magnet link whose torrent has not come: it has no files or size yet, and fetches nothing until a peer gives it the torrent"`
	State       string  `json:"state"              jsonschema:"downloading, seeding, paused, stopped or checking (its data against what the torrent says)"`
	Complete    bool    `json:"complete"           jsonschema:"whether every file it is to fetch is here"`
	SizeBytes   int64   `json:"size_bytes"         jsonschema:"the size of what it fetches"`
	DoneBytes   int64   `json:"done_bytes"         jsonschema:"how much of that is here"`
	PercentDone int     `json:"percent_done"       jsonschema:"how much is here, in hundredths, rounded down"`
	DownRate    int64   `json:"down_rate"          jsonschema:"bytes a second coming in now"`
	UpRate      int64   `json:"up_rate"            jsonschema:"bytes a second going out now"`
	UpTotal     int64   `json:"uploaded_bytes"     jsonschema:"bytes sent to peers since rTorrent loaded it"`
	Ratio       float64 `json:"ratio"              jsonschema:"what was sent over what was fetched"`
	Label       string  `json:"label"              jsonschema:"its label, which ruTorrent and most other tools keep where rTorrent's custom1 is; empty for none"`
	Directory   string  `json:"directory"          jsonschema:"the folder its data is in"`
	Peers       int64   `json:"peers_connected"    jsonschema:"how many peers it is connected to"`
	Seeders     int64   `json:"seeders_connected"  jsonschema:"how many of those have all of it"`
	Private     bool    `json:"private,omitempty"  jsonschema:"whether its torrent is private: peers only from its trackers"`
	Priority    string  `json:"priority"           jsonschema:"off, low, normal or high"`
	Message     string  `json:"message,omitempty"  jsonschema:"what rTorrent last said went wrong with it, such as a tracker that would not answer"`
	Added       string  `json:"added,omitempty"    jsonschema:"when rTorrent loaded it"`
	Started     string  `json:"started,omitempty"  jsonschema:"when it was last started"`
	Finished    string  `json:"finished,omitempty" jsonschema:"when it finished fetching, if it has"`
	Created     string  `json:"created,omitempty"  jsonschema:"when its torrent was made, as the torrent says"`
}

// downloadField is one command a download's answer is read from, and where its answer goes.
type downloadField struct {
	command string
	set     func(d *download, raw *rawDownload, v any)
}

// rawDownload is what rTorrent answers that a download's state and share are worked out from.
type rawDownload struct {
	state, active, hashing, complete, ratio, priority int64
}

// downloadFields are what each download is asked, in the order a row of d.multicall2 answers them.
var downloadFields = []downloadField{
	{"d.hash", func(d *download, _ *rawDownload, v any) { d.Hash = text(v) }},
	{"d.name", func(d *download, _ *rawDownload, v any) { d.Name = text(v) }},
	{"d.state", func(_ *download, r *rawDownload, v any) { r.state = number(v) }},
	{"d.is_active", func(_ *download, r *rawDownload, v any) { r.active = number(v) }},
	{"d.hashing", func(_ *download, r *rawDownload, v any) { r.hashing = number(v) }},
	{"d.complete", func(_ *download, r *rawDownload, v any) { r.complete = number(v) }},
	{"d.size_bytes", func(d *download, _ *rawDownload, v any) { d.SizeBytes = number(v) }},
	{"d.completed_bytes", func(d *download, _ *rawDownload, v any) { d.DoneBytes = number(v) }},
	{"d.down.rate", func(d *download, _ *rawDownload, v any) { d.DownRate = number(v) }},
	{"d.up.rate", func(d *download, _ *rawDownload, v any) { d.UpRate = number(v) }},
	{"d.up.total", func(d *download, _ *rawDownload, v any) { d.UpTotal = number(v) }},
	{"d.ratio", func(_ *download, r *rawDownload, v any) { r.ratio = number(v) }},
	{"d.custom1", func(d *download, _ *rawDownload, v any) { d.Label = text(v) }},
	{"d.directory", func(d *download, _ *rawDownload, v any) { d.Directory = text(v) }},
	{"d.peers_connected", func(d *download, _ *rawDownload, v any) { d.Peers = number(v) }},
	{"d.peers_complete", func(d *download, _ *rawDownload, v any) { d.Seeders = number(v) }},
	{"d.is_private", func(d *download, _ *rawDownload, v any) { d.Private = number(v) != 0 }},
	{"d.priority", func(_ *download, r *rawDownload, v any) { r.priority = number(v) }},
	{"d.message", func(d *download, _ *rawDownload, v any) { d.Message = text(v) }},
	{"d.load_date", func(d *download, _ *rawDownload, v any) { d.Added = when(number(v)) }},
	{"d.timestamp.started", func(d *download, _ *rawDownload, v any) { d.Started = when(number(v)) }},
	{"d.timestamp.finished", func(d *download, _ *rawDownload, v any) { d.Finished = when(number(v)) }},
	{"d.creation_date", func(d *download, _ *rawDownload, v any) { d.Created = when(number(v)) }},
	{"d.is_meta", func(d *download, _ *rawDownload, v any) { d.Magnet = number(v) != 0 }},
}

// priorities are rTorrent's priorities of a download by number.
var priorities = []string{"off", "low", "normal", "high"}

// downloadOf is a download from its answers, in the order of downloadFields.
func downloadOf(answers []any) download {
	var d download
	var raw rawDownload
	for i, f := range downloadFields {
		if i < len(answers) {
			f.set(&d, &raw, answers[i])
		}
	}

	d.Hash = strings.ToUpper(d.Hash)
	d.Complete = raw.complete != 0
	d.PercentDone = percent(d.DoneBytes, d.SizeBytes)
	// rTorrent keeps the ratio in thousandths
	d.Ratio = float64(raw.ratio) / 1000
	d.Priority = strconv.FormatInt(raw.priority, 10)
	if raw.priority >= 0 && int(raw.priority) < len(priorities) {
		d.Priority = priorities[raw.priority]
	}
	d.State = stateOf(raw.hashing, raw.state, raw.active, d.Complete)

	return d
}

// states are the states a download is in, as the tools say them.
var states = []string{"downloading", "seeding", "paused", "stopped", "checking"}

// nameMagnets gives each download that is still a magnet link the name its link carries, in place of the hash rTorrent calls it by.
func (r *registry) nameMagnets(ctx context.Context, all []download) {
	var hashes []string
	for _, d := range all {
		if d.Magnet {
			hashes = append(hashes, d.Hash)
		}
	}
	if len(hashes) == 0 {
		return
	}

	// one whose link could not be read keeps the name rTorrent gives it
	names, _ := r.magnetNames(ctx, hashes)
	for i, d := range all {
		if name := names[d.Hash]; d.Magnet && name != "" {
			all[i].Name = name
		}
	}
}

// listed is every download in a view, as download_list answers one, by name.
func (r *registry) listed(ctx context.Context, view string) ([]download, error) {
	args := make([]any, 0, 1+len(downloadFields))
	args = append(args, view)
	for _, f := range downloadFields {
		args = append(args, f.command+"=")
	}
	got, err := r.rt.DMulticall2(ctx, "", args)
	if err != nil {
		if strings.Contains(err.Error(), "Could not find view") {
			return nil, fmt.Errorf("rTorrent has no view %q: main holds every download, and view_list names the rest", view)
		}

		return nil, err
	}

	all := make([]download, 0, len(got.Answer))
	for _, row := range got.Answer {
		all = append(all, downloadOf(row))
	}
	r.nameMagnets(ctx, all)
	slices.SortFunc(all, func(a, b download) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Hash, b.Hash))
	})

	return all, nil
}

func registerDownloadTools(r *registry) {
	type downloadListIn struct {
		View  string `json:"view,omitempty"  jsonschema:"the rTorrent view to list, main for every download (the default); view_list names the others"`
		State string `json:"state,omitempty" jsonschema:"only the downloads in this state: downloading, seeding, paused, stopped or checking"`
		Label string `json:"label,omitempty" jsonschema:"only the downloads with this label, as it is written"`
		Name  string `json:"name,omitempty"  jsonschema:"only the downloads whose name holds this, in any case"`
		mcpregistry.PageIn
	}
	type downloadListOut struct {
		Downloads []download `json:"downloads" jsonschema:"the downloads, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "download_list",
		Description: "List the downloads rTorrent holds, by name: each one's hash, state, size and how much is here, its rates and ratio, its label and folder, and what last went wrong with it. A view, a state, a label or part of a name narrows the list.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadListIn) (*mcp.CallToolResult, downloadListOut, error) {
		out := downloadListOut{}
		if in.State != "" && !slices.Contains(states, in.State) {
			return nil, out, fmt.Errorf("%q is no state a download is in: it is one of %s", in.State, strings.Join(states, ", "))
		}
		all, err := r.listed(ctx, cmp.Or(in.View, "main"))
		if err != nil {
			return nil, out, err
		}

		all = slices.DeleteFunc(all, func(d download) bool {
			return in.State != "" && d.State != in.State || in.Label != "" && d.Label != in.Label || in.Name != "" && !strings.Contains(strings.ToLower(d.Name), strings.ToLower(in.Name))
		})
		out.Downloads, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type downloadGetIn struct {
		Hash string `json:"hash" jsonschema:"the download's info hash, as download_list gives it"`
	}
	type tracker struct {
		Index      int    `json:"index"                 jsonschema:"its place in the download's list, from 0, which tracker_edit takes"`
		URL        string `json:"url"                   jsonschema:"where the tracker is asked"`
		Enabled    bool   `json:"enabled"               jsonschema:"whether rTorrent asks it"`
		Answered   int64  `json:"answered"              jsonschema:"how many times it has answered since the download was loaded"`
		Failed     int64  `json:"failed"                jsonschema:"how many times in a row it has not answered, 0 once it does"`
		Seeders    int64  `json:"seeders"               jsonschema:"how many peers it last said have all of it"`
		Leechers   int64  `json:"leechers"              jsonschema:"how many it last said are still fetching"`
		LastAnswer string `json:"last_answer,omitempty" jsonschema:"when it last answered"`
		Message    string `json:"message,omitempty"     jsonschema:"what went wrong the last time it was asked"`
	}
	type peer struct {
		ID          string `json:"id"                  jsonschema:"the peer's id, which peer_edit takes"`
		Address     string `json:"address"             jsonschema:"the peer's address"`
		Port        int64  `json:"port"                jsonschema:"the port it is reached on"`
		Client      string `json:"client,omitempty"    jsonschema:"the program it says it is"`
		PercentDone int64  `json:"percent_done"        jsonschema:"how much of the download it has, in hundredths"`
		DownRate    int64  `json:"down_rate"           jsonschema:"bytes a second coming from it"`
		UpRate      int64  `json:"up_rate"             jsonschema:"bytes a second going to it"`
		Incoming    bool   `json:"incoming,omitempty"  jsonschema:"whether it called rTorrent, rather than rTorrent it"`
		Encrypted   bool   `json:"encrypted,omitempty" jsonschema:"whether what passes between them is encrypted"`
	}
	type downloadGetOut struct {
		download
		Files       int64             `json:"files"                  jsonschema:"how many files it has; file_list lists them"`
		ChunkBytes  int64             `json:"chunk_bytes"            jsonschema:"the size of each piece it is fetched and checked in"`
		Path        string            `json:"path"                   jsonschema:"its data: the file, or the folder of its files"`
		TorrentFile string            `json:"torrent_file,omitempty" jsonschema:"the .torrent file rTorrent keeps it by, in its session folder"`
		Views       []string          `json:"views"                  jsonschema:"the views it is in"`
		Throttle    string            `json:"throttle,omitempty"     jsonschema:"the named throttle that limits it, as throttle_set makes one"`
		Custom      map[string]string `json:"custom,omitempty"       jsonschema:"what other programs keep on it by name, as rTorrent's d.custom holds it"`
		Trackers    []tracker         `json:"trackers"               jsonschema:"the trackers it asks for peers"`
		PeerList    []peer            `json:"peers"                  jsonschema:"the peers it is connected to now"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "download_get",
		Description: "Show one download: what download_list says of it, and its path, how many files it has, the views it is in, its throttle, its trackers and how each last answered, and the peers it is connected to.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadGetIn) (*mcp.CallToolResult, downloadGetOut, error) {
		out := downloadGetOut{}
		hash := strings.ToUpper(strings.TrimSpace(in.Hash))

		answers := make([]any, len(downloadFields))
		asks := make([]question, 0, len(downloadFields)+5)
		for i, f := range downloadFields {
			asks = append(asks, question{command: f.command, into: &answers[i]})
		}
		asks = append(asks,
			question{command: "d.size_files", into: &out.Files},
			question{command: "d.chunk_size", into: &out.ChunkBytes},
			question{command: "d.base_path", into: &out.Path},
			question{command: "d.loaded_file", into: &out.TorrentFile},
			question{command: "d.views", into: &out.Views},
			question{command: "d.throttle_name", into: &out.Throttle},
			question{command: "d.custom.items", into: &out.Custom},
		)
		if _, err := r.ask(ctx, hash, asks); err != nil {
			if isNotFound(err) {
				return nil, out, noSuch(hash)
			}

			return nil, out, err
		}
		one := []download{downloadOf(answers)}
		r.nameMagnets(ctx, one)
		out.download = one[0]

		trackers, err := r.rt.TMulticall(ctx, hash, r.withTrackerMessage("", "t.url=", "t.is_enabled=", "t.success_counter=", "t.failed_counter=", "t.scrape_complete=", "t.scrape_incomplete=", "t.success_time_last="))
		if lacks(err, trackerMessage) {
			// an older rTorrent: every tracker is read all the same, without what it last said
			r.noTrackerMessage.Store(true)
			trackers, err = r.rt.TMulticall(ctx, hash, r.withTrackerMessage("", "t.url=", "t.is_enabled=", "t.success_counter=", "t.failed_counter=", "t.scrape_complete=", "t.scrape_incomplete=", "t.success_time_last="))
		}
		if err != nil {
			return nil, out, err
		}
		for i, row := range trackers.Answer {
			if len(row) < 7 {
				continue
			}
			t := tracker{Index: i, URL: text(row[0]), Enabled: number(row[1]) != 0, Answered: number(row[2]), Failed: number(row[3]), Seeders: number(row[4]), Leechers: number(row[5]), LastAnswer: when(number(row[6]))}
			if len(row) > 7 {
				t.Message = text(row[7])
			}
			out.Trackers = append(out.Trackers, t)
		}

		peers, err := r.rt.PMulticall(ctx, hash, []any{"", "p.id=", "p.address=", "p.port=", "p.client_version=", "p.completed_percent=", "p.down_rate=", "p.up_rate=", "p.is_incoming=", "p.is_encrypted="})
		if err != nil {
			return nil, out, err
		}
		for _, row := range peers.Answer {
			if len(row) < 9 {
				continue
			}
			out.PeerList = append(out.PeerList, peer{ID: text(row[0]), Address: text(row[1]), Port: number(row[2]), Client: text(row[3]), PercentDone: number(row[4]), DownRate: number(row[5]), UpRate: number(row[6]), Incoming: number(row[7]) != 0, Encrypted: number(row[8]) != 0})
		}

		return nil, out, nil
	})
}
