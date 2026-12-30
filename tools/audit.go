package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Every audit only reports: what is wrong is found by code, and putting it right is left to a person and the tools that change things.

// Severities of what an audit finds, the gravest first: critical is data lost or a download that cannot finish or be shared, warning what will
// become that if left, notice what is worth knowing and harms nothing yet.
const (
	critical = "critical"
	warning  = "warning"
	notice   = "notice"
)

var severities = []string{critical, warning, notice}

// defaultMinFree is the least free space audit_space is content with where downloads are kept; rTorrent itself closes downloads at 500 MB.
// sameDisk is how near two downloads' free space is for them to be taken to share a disk.
const (
	defaultMinFree = 1 << 30
	sameDisk       = 64 << 20
)

// auditFinding is one thing an audit found wrong.
type auditFinding struct {
	Audit    string `json:"audit,omitempty"      jsonschema:"the audit that found it, in audit_all's answer"`
	Severity string `json:"severity"             jsonschema:"critical: data is lost, or a download cannot finish or be shared; warning: it will be if left; notice: worth knowing, harming nothing yet"`
	Check    string `json:"check"                jsonschema:"what was found wrong, as one word that by_check counts"`
	Hash     string `json:"hash,omitempty"       jsonschema:"the download it is about, which every download tool takes; absent for a finding about a disk or a setting"`
	Name     string `json:"name"                 jsonschema:"the download's name, the folder or the path a finding about a disk is about, or the setting one about rTorrent's settings is"`
	Detail   string `json:"detail"               jsonschema:"the same in a sentence, with what it means and what to look at next"`
	Bytes    int64  `json:"size_bytes,omitempty" jsonschema:"how much it holds on disk, for a finding about data no download owns, where that was measured"`
}

// auditIn is what every audit takes beside its own limits: how many findings to list, and from where.
type auditIn struct {
	mcpregistry.PageIn
}

// auditOut is what every audit answers: what it found, the gravest first, counted by check, and how much it looked at.
type auditOut struct {
	Findings []auditFinding `json:"findings"`
	ByCheck  map[string]int `json:"by_check"       jsonschema:"how many findings there are of each check, on this page or not"`
	Checked  int            `json:"checked"        jsonschema:"how many downloads the audit looked at, or settings for audit_settings: no findings beside none checked says there was nothing to look at, not that all is well"`
	Note     string         `json:"note,omitempty" jsonschema:"what the audit could not look at, so what it found may be short"`
	mcpregistry.PageOut
}

// findings collects what an audit finds, and answers it paged.
type findings struct {
	all     []auditFinding
	checked int
	// note is what the audit could not look at
	note string
}

// add notes a finding.
func (f *findings) add(severity, check, hash, name, detail string, args ...any) {
	f.all = append(f.all, auditFinding{Severity: severity, Check: check, Hash: hash, Name: name, Detail: fmt.Sprintf(detail, args...)})
}

// answer is what was found, the gravest first and then by name, one page of it, counted by check.
func (f *findings) answer(in mcpregistry.PageIn) auditOut {
	slices.SortStableFunc(f.all, func(a, b auditFinding) int {
		return cmp.Or(cmp.Compare(slices.Index(severities, a.Severity), slices.Index(severities, b.Severity)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Hash, b.Hash), cmp.Compare(a.Check, b.Check))
	})

	out := auditOut{ByCheck: map[string]int{}, Checked: f.checked, Note: f.note}
	for _, found := range f.all {
		out.ByCheck[found.Check]++
	}
	out.Findings, out.PageOut = mcpregistry.Page(f.all, in)

	return out
}

// audited is a download as the audits read it. name is what a finding calls it, which for a magnet link is the name the link gives it, and file
// what rTorrent calls it, which its data is kept by.
type audited struct {
	hash, name, file, directory, message                        string
	state, active, complete, hashing, hashFailed, meta, private int64
	peers, seeders, downRate, left, free                        int64
	multi, size, upTotal, ratio, finished, added                int64
	done, changed, started                                      int64
}

// auditFields are what each download is asked for the audits, in the order audited reads them.
var auditFields = []string{
	"d.hash=", "d.name=", "d.directory=", "d.message=", "d.state=", "d.is_active=", "d.complete=", "d.hashing=", "d.hashing_failed=", "d.is_meta=", "d.is_private=",
	"d.peers_connected=", "d.peers_complete=", "d.down.rate=", "d.left_bytes=", "d.free_diskspace=", "d.is_multi_file=", "d.size_bytes=", "d.up.total=", "d.ratio=",
	"d.timestamp.finished=", "d.load_date=", "d.completed_bytes=", "d.state_changed=", "d.timestamp.started=",
}

// lowSpace is what rTorrent says of a download it closed as space ran low where it is kept, leaving it started but paused. It marks it failed as a
// check does, though its data is as it was, and the next word from a tracker clears what it says, so check_failed names both.
const lowSpace = "Low diskspace."

// data is where a download's data is: its file, or the folder of its files.
func (d audited) data() string {
	return held{directory: d.directory, name: d.file, multi: d.multi}.data()
}

// since is when a download came to be as it is, in seconds since 1970: when it was last started or stopped, as near as rTorrent keeps it, or 0.
// A magnet link is loaded anew each time rTorrent starts, which moves every time it keeps but when it was first started, so the earliest stands.
func (d audited) since() int64 {
	if d.meta == 0 {
		return cmp.Or(d.changed, d.started, d.added)
	}

	var earliest int64
	for _, at := range []int64{d.changed, d.started, d.added} {
		if at > 0 && (earliest == 0 || at < earliest) {
			earliest = at
		}
	}

	return earliest
}

// auditedDownloads is every download, as the audits read them, in one request.
func (r *registry) auditedDownloads(ctx context.Context) ([]audited, error) {
	all, _, err := r.auditedNamed(ctx)

	return all, err
}

// auditedNamed is auditedDownloads for an audit that goes by names: unnamed says so when the names of magnet links could not be read, which are
// then called by their hashes.
func (r *registry) auditedNamed(ctx context.Context) (all []audited, unnamed string, err error) {
	got, err := r.rt.DMulticall2(ctx, "", append([]any{"main"}, anys(auditFields)...))
	if err != nil {
		return nil, "", err
	}

	out := make([]audited, 0, len(got.Answer))
	var magnets []string
	for _, a := range got.Answer {
		if len(a) < len(auditFields) {
			continue
		}
		d := audited{
			hash: strings.ToUpper(text(a[0])), name: text(a[1]), file: text(a[1]), directory: text(a[2]), message: text(a[3]), state: number(a[4]), active: number(a[5]),
			complete: number(a[6]), hashing: number(a[7]), hashFailed: number(a[8]), meta: number(a[9]), private: number(a[10]), peers: number(a[11]),
			seeders: number(a[12]), downRate: number(a[13]), left: number(a[14]), free: number(a[15]), multi: number(a[16]), size: number(a[17]), upTotal: number(a[18]),
			ratio: number(a[19]), finished: number(a[20]), added: number(a[21]), done: number(a[22]), changed: number(a[23]), started: number(a[24]),
		}
		if d.meta != 0 {
			magnets = append(magnets, d.hash)
		}
		out = append(out, d)
	}

	if len(magnets) > 0 {
		names, err := r.magnetNames(ctx, magnets)
		if err != nil {
			unnamed = fmt.Sprintf("the names of %d magnet links could not all be read, so some are called by their hashes: %v", len(magnets), err)
		}
		for i, d := range out {
			if name := names[d.hash]; d.meta != 0 && name != "" {
				out[i].name = name
			}
		}
	}

	return out, unnamed, nil
}

// anys is a list of texts as a list of any.
func anys(texts []string) []any {
	out := make([]any, len(texts))
	for i, t := range texts {
		out[i] = t
	}

	return out
}

// defaultStuckDays is how long audit_downloads lets a started download go with nothing coming in before it calls it stuck.
const defaultStuckDays = 7

// downloadAudit finds downloads that cannot get on: data rTorrent found wrong, a check that failed, nothing to fetch from, those left stopped or
// paused part way, and those started stuckDays ago or more with nothing coming in, magnet links whose torrents never came among them.
func (r *registry) downloadAudit(ctx context.Context, stuckDays int) (*findings, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{checked: len(all)}
	nowSeconds := time.Now().Unix()
	for _, d := range all {
		started, incomplete := d.state != 0, d.complete == 0
		switch {
		case d.message == lowSpace:
			// audit_space says this one
		case d.hashFailed != 0:
			f.add(critical, "check_failed", d.hash, d.name, "rTorrent holds %s back until its data is checked again: its last check found data that did not match its torrent, or it was stopped as space ran low. download_check checks it, and fetches again what does not match", d.name)
		case d.message != "" && !strings.HasPrefix(d.message, "Tracker:"):
			f.add(critical, "data_error", d.hash, d.name, "rTorrent says of %s: %s. Its data may be missing or damaged: download_check checks it against the torrent", d.name, strings.TrimSuffix(d.message, "."))
		}

		// how long it has been as it is, in days, where rTorrent says when that began. Its clock may be a little ahead of this machine's
		days, since := -1, d.since()
		if since > 0 {
			days = int(max(0, nowSeconds-since) / 86400)
		}
		left := sized(d.left) + " still to fetch"
		if d.done == 0 {
			left = "none of it fetched yet"
		}
		waiting := started && d.active != 0 && incomplete && d.hashing == 0 && d.downRate == 0
		switch {
		case !started && incomplete && d.message != lowSpace:
			f.add(notice, "stopped_part_way", d.hash, d.name, "%s is stopped with %s: download_start goes on with it, download_remove takes it away", d.name, left)
		case started && d.active == 0 && incomplete && d.message != lowSpace:
			f.add(notice, "paused_part_way", d.hash, d.name, "%s is paused with %s: download_resume goes on with it", d.name, left)
		case waiting && d.meta != 0 && days >= stuckDays:
			search := "its link gives it no name to search for"
			if d.name != d.file {
				search = fmt.Sprintf("search for %q where you find torrents, and add one that has peers", d.name)
			}
			f.add(warning, "magnet_stuck", d.hash, d.name, "%s is a magnet link whose torrent has not come in %d days, since %s: no peer has given it, and after this long none is likely to. To get it, %s; then download_remove takes this one away", d.name, days, when(since), search)
		case waiting && d.meta == 0 && days >= stuckDays:
			why := fmt.Sprintf("though %d peers are connected", d.peers)
			switch {
			case d.peers == 0:
				why = "and there is no peer to fetch it from"
			case d.seeders == 0:
				why = fmt.Sprintf("and none of the %d peers connected has all of it", d.peers)
			}
			f.add(warning, "stuck_part_way", d.hash, d.name, "%s has been started for %d days, since %s, with %d%% of it here and nothing coming in, %s. It may never finish: add another copy of it that has peers first, then download_remove takes this one away", d.name, days, when(since), percent(d.done, d.size), why)
		case waiting && d.meta != 0 && d.peers > 0:
			f.add(notice, "magnet_waiting", d.hash, d.name, "%s is a magnet link whose torrent has not come, though %d peers are connected: none has handed it over yet. Most links get theirs within minutes, so one that stays like this is found as stuck after %d days", d.name, d.peers, stuckDays)
		case waiting && d.peers == 0:
			what := "%s has %s still to fetch and no peer to fetch it from: audit_trackers says whether its trackers answer"
			if d.meta != 0 {
				what = "%s is a magnet link whose torrent has not come, as no peer has given it (%s): audit_trackers says whether its trackers answer"
			}
			f.add(warning, "nothing_to_fetch_from", d.hash, d.name, what, d.name, sized(d.left))
		case waiting && d.seeders == 0:
			f.add(notice, "no_whole_copy", d.hash, d.name, "%s is connected to %d peers and none of them has all of it, so it may never finish: %s is still to fetch", d.name, d.peers, sized(d.left))
		}
	}

	return f, nil
}

// unregistered is what a tracker says of a torrent it no longer knows, in the words trackers use: it was removed there, or replaced.
var unregistered = regexp.MustCompile(`(?i)unregistered|not registered|torrent not found|unknown torrent|torrent does not exist|not authorized|infohash not found`)

// trackerAudit finds downloads whose trackers do not serve them: a tracker that no longer knows the torrent, every tracker failing, or none to ask.
func (r *registry) trackerAudit(ctx context.Context) (*findings, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}

	// every download's trackers in one request; a stopped download asks no tracker, so what its trackers last said is no news
	var started []audited
	for _, d := range all {
		if d.state != 0 {
			started = append(started, d)
		}
	}
	var rows [][][]any
	var errs []error
	ask := func() error {
		requests := make([]rtorrentrpc.Request, len(started))
		rows = make([][][]any, len(started))
		into := make([]any, len(started))
		for i, d := range started {
			requests[i] = rtorrentrpc.Request{Method: "t.multicall", Params: append([]any{d.hash}, r.withTrackerMessage("", "t.url=", "t.is_enabled=", "t.failed_counter=", "t.failed_time_last=", "t.success_time_last=")...)}
			into[i] = &rows[i]
		}
		errs, err = r.conn.Multicall(ctx, requests, into)

		return err
	}
	if err := ask(); err != nil {
		return nil, err
	}
	// an older rTorrent has no command for what a tracker last said: the trackers are read again without it, and rTorrent's own word for the
	// download is what is left to go by
	if slices.ContainsFunc(errs, func(err error) bool { return lacks(err, trackerMessage) }) {
		r.noTrackerMessage.Store(true)
		if err := ask(); err != nil {
			return nil, err
		}
	}

	f := &findings{checked: len(started)}
	for i, d := range started {
		if errs[i] != nil {
			if isNotFound(errs[i]) {
				continue
			}

			return nil, errs[i]
		}
		var enabled, failing int
		var said string
		for _, t := range rows[i] {
			if len(t) < 5 || number(t[1]) == 0 {
				continue
			}
			enabled++
			// failing now: it failed, and has not answered since
			if number(t[2]) > 0 && number(t[3]) >= number(t[4]) {
				failing++
			}
			if len(t) < 6 {
				continue
			}
			if m := text(t[5]); unregistered.MatchString(m) {
				said = fmt.Sprintf("its tracker at %s says %q", trackerAt(text(t[0])), m)
			}
		}
		if said == "" && unregistered.MatchString(d.message) {
			said = "rTorrent says " + d.message
		}

		switch {
		case said != "":
			f.add(critical, "unregistered", d.hash, d.name, "a tracker no longer knows %s, as when it was removed or replaced there: %s. It may be shared no more: download_remove takes it away", d.name, said)
		case enabled == 0 && d.private != 0:
			f.add(warning, "no_tracker", d.hash, d.name, "%s is private and has no tracker rTorrent asks, so it finds no peers: tracker_edit turns one on, tracker_add adds one", d.name)
		case enabled == 0:
			f.add(notice, "no_tracker", d.hash, d.name, "%s has no tracker rTorrent asks, so it finds peers only as rTorrent finds them itself, if it does: tracker_add adds one", d.name)
		case failing == enabled:
			f.add(warning, "trackers_failing", d.hash, d.name, "none of %s's %d trackers answered the last time it was asked: %s. download_get says each one's last words", d.name, enabled, cmp.Or(d.message, "it said nothing more"))
		}
	}

	return f, nil
}

// spaceAudit finds where the downloads still fetching will not fit, and where there is little room left, by the free space rTorrent sees at each
// open download's folder; a closed one sees none. Downloads that see about the same free space are taken to share a disk.
func (r *registry) spaceAudit(ctx context.Context, minFree int64) (*findings, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}

	// one rTorrent closed as space ran low sees no free space
	var stopped []audited
	for _, d := range all {
		if d.message == lowSpace && d.active == 0 {
			stopped = append(stopped, d)
		}
	}
	open := slices.DeleteFunc(all, func(d audited) bool { return d.free <= 0 })
	slices.SortFunc(open, func(a, b audited) int {
		return cmp.Or(cmp.Compare(a.free, b.free), cmp.Compare(a.directory, b.directory))
	})
	f := &findings{checked: len(open) + len(stopped)}
	for _, d := range stopped {
		f.add(critical, "stopped_low_space", d.hash, d.name, "rTorrent stopped %s as space ran low where it is kept, with %s still to fetch: free some space there, then download_check checks its data and goes on with it", d.name, sized(d.left))
	}

	type disk struct {
		folder     string
		free, left int64
		fetching   int
	}
	var disks []*disk
	for _, d := range open {
		// what is being written as the free space is read moves it a little, so free space within sameDisk of the last is the same disk
		if len(disks) == 0 || d.free-disks[len(disks)-1].free > sameDisk {
			disks = append(disks, &disk{folder: d.directory, free: d.free})
		}
		k := disks[len(disks)-1]
		if d.state == 0 || d.complete != 0 {
			continue
		}

		k.left += d.left
		k.fetching++
		if d.left > d.free {
			f.add(critical, "will_not_fit", d.hash, d.name, "%s has %s still to fetch, and only %s is free where it is kept: download_move moves it where there is room", d.name, sized(d.left), sized(d.free))
		}
	}

	for _, k := range disks {
		if k.fetching > 1 && k.left > k.free {
			f.add(warning, "fetching_will_not_fit", "", k.folder, "the %d downloads fetching beside %s have %s still to fetch together, and %s is free there", k.fetching, k.folder, sized(k.left), sized(k.free))
		}
		if k.free < minFree {
			f.add(warning, "low_space", "", k.folder, "only %s is free where %s is, less than %s", sized(k.free), k.folder, sized(minFree))
		}
	}

	return f, nil
}

// onTheNetwork is whether a host is reached across a network, not on this machine.
func onTheNetwork(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)

	return ip == nil || !ip.IsLoopback()
}

// settingsAudit finds what in rTorrent's settings, and in how this server reaches it, puts downloads or rTorrent's machine at risk.
func (r *registry) settingsAudit(ctx context.Context) (*findings, error) {
	var session, folder string
	var checkDone, saveDone int64
	asks := []question{{command: "session.path", into: &session}, {command: "session.on_completion", into: &saveDone}, {command: "directory.default", into: &folder}, {command: "pieces.hash.on_completion", into: &checkDone}}
	if _, err := r.ask(ctx, "", asks); err != nil {
		return nil, err
	}

	f := &findings{checked: len(asks) + 1}
	switch {
	case session == "":
		f.add(warning, "no_session", "", "session.path", "rTorrent keeps no session folder, so a restart forgets every download and how far it got: session.path in its config sets one, from its next start")
	case saveDone == 0:
		f.add(notice, "not_saved_when_done", "", "session.on_completion", "rTorrent does not save a download's state when it finishes, so a crash before it next saves forgets that it did: setting_set session.on_completion 1 has it save then")
	}
	if folder == "" {
		f.add(notice, "no_download_folder", "", "directory.default", "rTorrent has no download folder, so a download given none keeps its data wherever rTorrent was started: setting_set directory.default sets one")
	}
	if checkDone == 0 {
		f.add(notice, "not_checked_when_done", "", "pieces.hash.on_completion", "rTorrent does not check a download's data when it finishes, so data damaged on the way goes unseen until it is checked: setting_set pieces.hash.on_completion 1 has it check")
	}

	if u, err := url.Parse(r.conn.Address); err == nil && onTheNetwork(u.Hostname()) {
		switch u.Scheme {
		case "scgi":
			f.add(warning, "open_rpc_port", "", "network.scgi.open_port", "this server reaches rTorrent on its own port across the network, which asks for no login: anyone who can reach the port can have rTorrent run any program. Keep it to 127.0.0.1 or a socket, or put a web server with a login in front")
		case "http":
			f.add(warning, "plain_http", "", "RTORRENT_SERVER", "this server reaches rTorrent over plain http across the network, so what is sent, a login with it, can be read on the way: https:// keeps it private")
		}
	}

	return f, nil
}

// defaultIdleDays is how long audit_seeding lets a download seed with nothing sent before it says so.
const defaultIdleDays = 30

// seedingAudit finds complete downloads not seeding below a ratio of 1, and those seeding that have sent nothing in idleDays.
func (r *registry) seedingAudit(ctx context.Context, idleDays int) (*findings, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{}
	nowSeconds := time.Now().Unix()
	for _, d := range all {
		if d.complete == 0 || d.hashing != 0 {
			continue
		}
		f.checked++

		seeding := d.state != 0 && d.active != 0
		switch since := cmp.Or(d.finished, d.added); {
		case !seeding && d.ratio < 1000:
			severity, why := notice, ""
			if d.private != 0 {
				severity, why = warning, ", which its private tracker may hold against you"
			}
			f.add(severity, "stopped_below_ratio", d.hash, d.name, "%s is complete and not seeding, at a ratio of %.2f%s: download_start seeds it again", d.name, float64(d.ratio)/1000, why)
		case seeding && d.upTotal == 0 && since > 0 && nowSeconds-since >= int64(idleDays)*86400:
			f.add(notice, "sent_nothing", d.hash, d.name, "%s has sent nothing to anyone since %s, when it was complete: download_remove frees the %s it holds", d.name, when(since), sized(d.size))
		}
	}

	return f, nil
}

// pathKey is a path as paths are sorted for pathsAudit: a folder before the paths inside it, and those before any path beside it.
func pathKey(p string) string { return strings.ReplaceAll(p, "/", "\x00") }

// pathsAudit finds downloads whose data meets another's: two at one place of different sizes, and one inside another's folder.
func (r *registry) pathsAudit(ctx context.Context) (*findings, error) {
	all, err := r.auditedDownloads(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{checked: len(all)}
	at := map[string][]audited{}
	for _, d := range all {
		p := path.Clean(d.data())
		at[p] = append(at[p], d)
	}

	// two of the same size at one place are one copy of the data, as a cross-seed keeps it
	for p, here := range at {
		for _, d := range here {
			if i := slices.IndexFunc(here, func(o audited) bool { return o.size != d.size }); i >= 0 {
				f.add(critical, "shared_data", d.hash, d.name, "%s keeps its data at %s, where %s (%s) keeps data of another size, so each writes over the other's: download_move moves one elsewhere", d.name, p, here[i].name, here[i].hash)
			}
		}
	}

	paths := slices.Collect(maps.Keys(at))
	slices.SortFunc(paths, func(a, b string) int { return strings.Compare(pathKey(a), pathKey(b)) })
	// the folders of many-file downloads that the path being looked at may be inside, outermost first
	var folders []string
	for _, p := range paths {
		for len(folders) > 0 && !strings.HasPrefix(p, folders[len(folders)-1]+"/") {
			folders = folders[:len(folders)-1]
		}
		if len(folders) > 0 {
			folder := folders[len(folders)-1]
			outer := at[folder][0]
			for _, d := range at[p] {
				f.add(warning, "inside_another", d.hash, d.name, "%s keeps its data inside %s's folder %s, so download_remove with delete_data on %s (%s) takes it too", d.name, outer.name, folder, outer.name, outer.hash)
			}
		}
		if slices.ContainsFunc(at[p], func(d audited) bool { return d.multi != 0 }) {
			folders = append(folders, p)
		}
	}

	return f, nil
}

func registerAuditTools(r *registry) {
	type auditCount struct {
		Audit    string `json:"audit"`
		Critical int    `json:"critical"`
		Warning  int    `json:"warning"`
		Notice   int    `json:"notice"`
		Checked  int    `json:"checked"         jsonschema:"how many downloads it looked at"`
		Error    string `json:"error,omitempty" jsonschema:"why it could not run, when it could not: its findings are then missing from the answer"`
	}
	type auditAllOut struct {
		Audits   []auditCount `json:"audits"           jsonschema:"each audit, with how many findings of each severity it has: run the audit for its own limits"`
		Failed   []string     `json:"failed,omitempty" jsonschema:"the audits that could not run, so what they would find is not here: audits says why for each"`
		Critical int          `json:"critical"         jsonschema:"how many critical findings there are in all"`
		Warning  int          `json:"warning"          jsonschema:"how many warnings there are in all"`
		Notice   int          `json:"notice"           jsonschema:"how many notices there are in all"`
		auditOut
	}
	audits := []struct {
		name string
		run  func(context.Context) (*findings, error)
	}{
		{"audit_downloads", func(ctx context.Context) (*findings, error) { return r.downloadAudit(ctx, defaultStuckDays) }},
		{"audit_trackers", r.trackerAudit},
		{"audit_space", func(ctx context.Context) (*findings, error) { return r.spaceAudit(ctx, defaultMinFree) }},
		{"audit_seeding", func(ctx context.Context) (*findings, error) { return r.seedingAudit(ctx, defaultIdleDays) }},
		{"audit_paths", r.pathsAudit},
		{"audit_orphans", func(ctx context.Context) (*findings, error) {
			found, err := r.orphanAudit(ctx, nil, nil)
			if err != nil {
				return nil, err
			}

			return found.findings, nil
		}},
		{"audit_duplicates", r.duplicateAudit},
		{"audit_settings", r.settingsAudit},
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_all",
		Description: "Run every audit at its usual limits and say what is wrong with rTorrent's downloads, the gravest first: each finding names the audit that found it, and each audit is counted by severity. An audit that could not run is named in failed, with why, and the rest still answer. Start here, then run an audit with a count above none for its own limits. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditAllOut, error) {
		all := &findings{}
		out := auditAllOut{}
		var failed []error
		for _, audit := range audits {
			found, err := audit.run(ctx)
			if err != nil {
				// one audit that cannot run, as on an rTorrent without a command it asks, hides none of the others
				failed = append(failed, fmt.Errorf("%s: %w", audit.name, err))
				out.Failed = append(out.Failed, audit.name)
				out.Audits = append(out.Audits, auditCount{Audit: audit.name, Error: err.Error()})

				continue
			}

			count := auditCount{Audit: audit.name, Checked: found.checked}
			for _, f := range found.all {
				f.Audit = audit.name
				all.all = append(all.all, f)
				switch f.Severity {
				case critical:
					count.Critical++
				case warning:
					count.Warning++
				default:
					count.Notice++
				}
			}
			// audit_settings looks at settings and audit_orphans at what is on disk, not downloads
			if audit.name != "audit_settings" && audit.name != "audit_orphans" {
				all.checked = max(all.checked, found.checked)
			}
			out.Critical, out.Warning, out.Notice = out.Critical+count.Critical, out.Warning+count.Warning, out.Notice+count.Notice
			out.Audits = append(out.Audits, count)
		}
		if len(failed) == len(audits) {
			return nil, auditAllOut{}, errors.Join(failed...)
		}
		out.auditOut = all.answer(in.PageIn)

		return nil, out, nil
	})

	type downloadsIn struct {
		StuckDays *int `json:"stuck_days,omitempty" jsonschema:"how many days a started download may go with nothing coming in before it is found as stuck; 7 unless given"`
		mcpregistry.PageIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_downloads",
		Description: "Find downloads that cannot get on: data rTorrent found missing or not matching its torrent, one with nothing to fetch from or no peer with all of it, a magnet link whose torrent has not come, those left stopped or paused part way, and those started stuck_days ago or more with nothing coming in, the magnet links whose torrents never came among them. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadsIn) (*mcp.CallToolResult, auditOut, error) {
		days := defaultStuckDays
		if in.StuckDays != nil {
			if *in.StuckDays < 0 {
				return nil, auditOut{}, fmt.Errorf("stuck_days is %d: it is 0 or more", *in.StuckDays)
			}
			days = *in.StuckDays
		}
		found, err := r.downloadAudit(ctx, days)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "audit_trackers",
		Description: "Find started downloads their trackers do not serve: a tracker that no longer knows the torrent, as when it was removed there, every tracker failing, or none to ask. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
		found, err := r.trackerAudit(ctx)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})

	type spaceIn struct {
		MinFree int64 `json:"min_free_bytes,omitempty" jsonschema:"the least free space to be content with where downloads are kept; 1 GiB unless given"`
		mcpregistry.PageIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_space",
		Description: "Find where the downloads still fetching will not fit, one by one and together, and where little space is left, by the free space rTorrent sees where each is kept. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in spaceIn) (*mcp.CallToolResult, auditOut, error) {
		found, err := r.spaceAudit(ctx, cmp.Or(in.MinFree, defaultMinFree))
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})
	type seedingIn struct {
		IdleDays *int `json:"idle_days,omitempty" jsonschema:"how many days a download may seed with nothing sent before it is found; 30 unless given"`
		mcpregistry.PageIn
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_seeding",
		Description: "Find complete downloads not seeding at a ratio below 1, which a private tracker may hold against you, and those seeding that have sent nothing in idle_days, whose space download_remove would free. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in seedingIn) (*mcp.CallToolResult, auditOut, error) {
		days := defaultIdleDays
		if in.IdleDays != nil {
			if *in.IdleDays < 0 {
				return nil, auditOut{}, fmt.Errorf("idle_days is %d: it is 0 or more", *in.IdleDays)
			}
			days = *in.IdleDays
		}
		found, err := r.seedingAudit(ctx, days)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "audit_paths",
		Description: "Find downloads whose data meets another's: two kept at one place with different sizes, which write over each other, and one kept inside another's folder, whose data goes when that one is removed with delete_data. Two of one size at one place, as a cross-seed keeps them, are fine. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
		found, err := r.pathsAudit(ctx)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})

	type orphansIn struct {
		Folders         []string `json:"folders,omitempty"          jsonschema:"the folders downloads are fetched to, each by its whole path on rTorrent's machine; rTorrent's download folder unless given"`
		FinishedFolders []string `json:"finished_folders,omitempty" jsonschema:"folders finished downloads are moved to, to look in as well, each by its whole path; none unless given, as what is left there is most often meant to be"`
		mcpregistry.PageIn
	}
	type orphansOut struct {
		auditOut
		Bytes         int64      `json:"size_bytes"               jsonschema:"how much the data no download owns holds on disk together, as far as it was measured"`
		FetchingBytes int64      `json:"fetching_bytes"           jsonschema:"how much of that is where downloads are fetched to"`
		FinishedBytes int64      `json:"finished_bytes"           jsonschema:"how much of that is where finished downloads are moved to"`
		LookedIn      []lookedIn `json:"looked_in"                jsonschema:"the folders that were looked in, and as which kind"`
		KeptElsewhere []keptIn   `json:"kept_elsewhere,omitempty" jsonschema:"folders downloads keep their data in that were not looked in, the fullest first: name one in folders or finished_folders to look there"`
		MovedTo       []string   `json:"moved_to,omitempty"       jsonschema:"where rTorrent's own actions move finished downloads, as far as they say, when it was not looked in: name it in finished_folders to look there"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "audit_orphans",
		Description: "Find what is on disk where downloads are fetched to that no download rTorrent holds owns, with its size, as a download removed part way leaves (no_download); and downloads with data fetched that is not where rTorrent keeps it. It looks in rTorrent's download folder, or in folders, and never below them. A folder finished downloads are moved to is looked in only when finished_folders names it, and what is found there is said apart (no_download_finished): a download removed with its data kept leaves that, as one waiting to be copied elsewhere, so it is most often meant. looked_in says where it looked, and kept_elsewhere and moved_to where else data is kept. A program on rTorrent's machine lists the folders, so rTorrent must trust this caller, and it does nothing else for up to ten seconds while sizes are measured. Nothing is changed; orphan_remove deletes what is named.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in orphansIn) (*mcp.CallToolResult, orphansOut, error) {
		found, err := r.orphanAudit(ctx, in.Folders, in.FinishedFolders)
		if err != nil {
			return nil, orphansOut{}, err
		}
		out := orphansOut{auditOut: found.findings.answer(in.PageIn), FetchingBytes: found.bytes[fetching], FinishedBytes: found.bytes[finished], LookedIn: found.looked, KeptElsewhere: found.elsewhere, MovedTo: found.movedTo}
		out.Bytes = out.FetchingBytes + out.FinishedBytes
		if out.LookedIn == nil {
			out.LookedIn = []lookedIn{}
		}

		return nil, out, nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "audit_duplicates",
		Description: "Find downloads that look to be of one thing, going by their names: two releases of one film or one episode, as when it was added more than once. Each says which is furthest along, to keep. Two of one name and size, as a cross-seed keeps them, are left. A name is only a guess at what a download is. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
		found, err := r.duplicateAudit(ctx)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})

	add(r, readTool, &mcp.Tool{
		Name:        "audit_settings",
		Description: "Find what in rTorrent's settings, and in how this server reaches it, puts downloads or its machine at risk: no session folder, a download's data not checked or its state not saved when it finishes, no download folder, and rTorrent's own port or plain http open across the network. Nothing is changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, auditOut, error) {
		found, err := r.settingsAudit(ctx)
		if err != nil {
			return nil, auditOut{}, err
		}

		return nil, found.answer(in.PageIn), nil
	})
}
