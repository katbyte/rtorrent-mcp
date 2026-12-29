//go:build acceptance

package rtorrent_test

import (
	"testing"

	"github.com/katbyte/pandorest/sweep"
	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
)

// cases are the sweep's cases by the command each is for, as rTorrent names it.
type cases map[string]sweep.Case

// all gives every command named the same case.
func (c cases) all(k sweep.Case, commands ...string) {
	for _, name := range commands {
		c[name] = k
	}
}

// byOperation is the cases by the name of the client's method for each command, which the sweep goes by. A command the client has no
// method for is an error, so a case outlives no command.
func (c cases) byOperation(t *testing.T) map[string]sweep.Case {
	t.Helper()

	names := map[string]string{}
	for _, op := range rtorrent.Operations {
		names[op.Method] = op.Name
	}
	out := map[string]sweep.Case{}
	for command, k := range c {
		name, ok := names[command]
		if !ok {
			t.Errorf("a sweep case is for %s, which the client has no method for: take it out", command)

			continue
		}
		out[name] = k
	}

	return out
}

// sweepCases are how the sweep calls the reads that are not run on the download that is seeding, take an argument, or answer nothing on
// the test rTorrent, each with why.
func sweepCases(t *testing.T, d *testenv.Downloads) map[string]sweep.Case {
	t.Helper()

	on := func(download testenv.Download) map[string]any { return map[string]any{"download": download.Hash} }
	given := func(name string, value any) sweep.Case { return sweep.Case{Arguments: map[string]any{name: value}} }
	empty := func(why string) sweep.Case { return sweep.Case{Empty: why} }
	mayBe := func(why string) sweep.Case { return sweep.Case{MayBeEmpty: why} }

	c := cases{}

	// what only the download that is downloading has: a peer, bytes coming down, bytes still to come
	c.all(sweep.Case{Arguments: on(d.Leeching)}, "d.down.rate", "d.down.total", "d.left_bytes", "d.peers_complete", "d.peers_connected", "d.wanted_chunks", "d.is_not_partially_done")
	// what only the private folder of three files has
	c.all(sweep.Case{Arguments: on(d.Private)}, "d.is_multi_file", "d.is_private")
	// where a file starts is a number only for a file after the first
	c.all(sweep.Case{Arguments: map[string]any{"file": d.Private.Hash + ":f1"}}, "f.offset", "f.range_first")
	// what only a tracker that is down has
	c["d.message"] = sweep.Case{Arguments: on(d.Stuck)}
	// the dead tracker is asked again and again to start, and the others announce with no event once they have started
	c.all(sweep.Case{Arguments: map[string]any{"tracker": d.Stuck.Hash + ":t0"}}, "t.error_message", "t.failed_counter", "t.failed_time_last", "t.latest_event")
	// a file is held open while it is downloaded, and closed a while after
	c["f.is_open"] = sweep.Case{Arguments: map[string]any{"file": d.Leeching.Hash + ":f0"}}

	// the reads that take something
	for _, name := range []string{"tracker.mode", "up.max", "up.max.unlimited", "up.heuristics", "down.max", "down.max.unlimited", "down.heuristics"} {
		c["choke_group."+name] = given("argument", "default")
	}
	// rTorrent 0.16 keeps its choke groups apart from libtorrent's (USE_CHOKE_GROUP is 0 in command_groups.cc), so nothing is counted in one
	for _, name := range []string{"general.size", "up.rate", "down.rate", "up.total", "up.queued", "up.unchoked", "down.total", "down.queued", "down.unchoked"} {
		c["choke_group."+name] = sweep.Case{Arguments: map[string]any{"argument": "default"}, Empty: "rTorrent 0.16 counts nothing in a choke group"}
	}
	c["choke_group.index_of"] = given("value", "fixtures")
	c["cat"] = given("argument", []any{"fix", "tures"})
	c["d.custom"] = given("value", testenv.Custom)
	c["d.views.has"] = given("argument", testenv.View)
	c["system.env"] = given("value", "PATH")
	c.all(given("value", "fixtures"), "throttle.down.max", "throttle.up.max")
	c.all(sweep.Case{Arguments: map[string]any{"value": "fixtures"}, Empty: "nothing is put under the named throttle, so nothing goes through it"}, "throttle.down.rate", "throttle.up.rate")
	c["view.size"] = given("value", testenv.View)
	c["view.size_not_visible"] = sweep.Case{Arguments: map[string]any{"value": testenv.View}, Empty: "every made-up download is visible in its view"}
	c.all(given("value", 3<<20), "convert.kb", "convert.mb", "convert.xb", "convert.throttle")
	c.all(given("value", 1797993946), "convert.date", "convert.time", "convert.gm_date", "convert.gm_time", "convert.elapsed_time")

	// a download has no mode until rTorrent writes one into its session, which 0.16 never does
	c["d.mode"] = sweep.Case{Refused: "ENOENT", Why: "no download has a mode: rTorrent 0.16 never sets one"}

	// settings the test rTorrent leaves as they are, which is empty or zero
	c.all(empty("left unset by the test rTorrent"),
		"d.connection_leech", "d.connection_seed", "d.down.choke_heuristics.leech", "d.down.choke_heuristics.seed", "d.up.choke_heuristics.leech", "d.up.choke_heuristics.seed",
		"d.downloads_min", "d.uploads_min", "d.ignore_commands", "d.throttle_name",
		"f.prioritize_first", "f.prioritize_last", "file.prioritize_toc", "magnet.path",
		"network.bind_address", "network.bind_address.ipv4", "network.bind_address.ipv6", "network.bind_device.ipv4", "network.bind_device.ipv6",
		"network.block.ipv4", "network.block.ipv4in6", "network.block.ipv6", "network.block.outgoing",
		"network.http.cacert", "network.http.capath", "network.http.max_cache_connections", "network.http.proxy_address",
		"network.local_address", "network.local_address.ipv4", "network.local_address.ipv6", "network.prefer.ipv6", "network.proxy.global", "network.proxy.http",
		"network.receive_buffer.size", "network.send_buffer.size", "network.scgi.dont_route",
		"pieces.preload.type", "pieces.sync.always_safe", "pieces.sync.timeout_safe", "session.umask",
		"system.file.allocate", "system.files.advise_random", "system.files.advise_random.hashing",
		"throttle.min_downloads", "throttle.min_uploads", "network.local_port", "network.local_port.ipv4", "network.local_port.ipv6",
		"trackers.delay_scrape", "ui.focus.page_size", "view.filter.temp.log",
	)
	c["network.listen.port.random"] = empty("the test rTorrent listens on one port it is given")
	c["method.use_deprecated"] = empty("the test rTorrent is started without -D")
	c.all(empty("the test rTorrent has no screen, and sets none of its colours"), "ui.color.title", "ui.color.footer", "ui.color.label", "ui.color.info", "ui.color.alarm", "ui.color.complete", "ui.color.seeding", "ui.color.stopped", "ui.color.queued", "ui.color.incomplete", "ui.color.leeching", "ui.color.odd", "ui.color.even")
	c.all(empty("the test rTorrent reaches nobody outside, so has no DHT"), "dht.port", "dht.override_port")
	c.all(empty("the test rTorrent reaches nobody outside, so has no peer exchange"), "d.peer_exchange", "d.size_pex", "protocol.pex")
	c.all(empty("the test rTorrent loads no list of addresses to block"), "ipv4_filter.size_data")
	c["d.custom2"], c["d.custom3"], c["d.custom4"], c["d.custom5"] = empty("the made-up downloads keep a label in custom1 alone, as ruTorrent does"), empty("as custom2"), empty("as custom2"), empty("as custom2")
	c["d.group"] = empty("every download is in the first choke group, 0")
	c["false"] = empty("false answers false, always")
	c["strings.encryption"] = empty("rTorrent 0.16 answers an empty list here, always")

	// counts of what the test rTorrent does not do
	c.all(empty("nothing is being checked once the made-up downloads have settled, and none failed"), "d.hashing", "d.is_hash_checking", "d.hashing_failed", "pieces.hash.queue_size")
	c.all(empty("no made-up download is a magnet link still fetching its torrent"), "d.is_meta")
	c.all(empty("nobody downloads from the test rTorrent: the seeder has all of echo, and nothing else is reached"), "d.ratio", "d.up.rate", "d.up.total", "d.peers_accounted", "throttle.unchoked_uploads", "pieces.stats_preloaded", "pieces.stats_not_preloaded", "p.up_rate", "p.up_total")
	c.all(empty("the seeder has all of echo and downloads nothing"), "p.peer_rate", "p.peer_total")
	c.all(empty("no data came down that was not wanted"), "d.skip.rate", "d.skip.total")
	c["d.peers_not_connected"] = empty("the one peer the tracker names is connected")
	c.all(empty("the seeder is neither banned, snubbed nor preferred"), "p.banned", "p.is_snubbed", "p.snubbed", "p.is_unwanted", "p.is_preferred")
	c["p.is_incoming"] = empty("the test rTorrent called the seeder, not the other way round")
	c.all(empty("rTorrent tries a plain connection first, and the seeder takes it"), "p.is_encrypted", "p.is_obfuscated")
	c.all(empty("the made-up folder's files share no folder below its own"), "f.match_depth_next", "f.match_depth_prev")
	c["f.is_create_queued"] = empty("a file is made when its download is loaded, so none waits")
	c.all(empty("the tracker in the container sends no tracker id, no warning and no count of finished downloads"), "t.id", "t.warning_message", "t.scrape_downloaded")
	c["t.group"] = empty("a torrent's own tracker is in the first group, 0")
	c["t.is_extra_tracker"] = empty("the tracker is the torrent's own, not one added")

	c["t.latest_new_peers"] = mayBe("a tracker's first answer names the seeder as a new peer, and each after names none")
	c["d.is_pex_active"] = mayBe("a download starts with peer exchange marked active, and libtorrent clears the mark a while later")

	// what is under way only for a moment
	c.all(mayBe("a tracker is busy only while it announces, which the tracker in the container answers at once"), "d.tracker.has_active", "d.tracker.has_active_not_scrape", "t.is_busy", "t.is_open", "network.http.current_open", "system.sockets.http.size")
	c.all(mayBe("a handshake, a write or a reservation is under way only for a moment"), "network.total_handshakes", "pieces.memory.sync_queue", "pieces.sync.queue_size", "system.sockets.files.size", "system.sockets.files.min_alloc", "system.sockets.http.min_alloc", "system.sockets.http.min_alloc.limit", "system.sockets.internal.min_alloc", "system.sockets.internal.min_alloc.limit", "system.sockets.rpc.min_alloc", "system.sockets.rpc.min_alloc.limit")

	for name, k := range c {
		if k.Empty != "" && k.MayBeEmpty != "" {
			panic(name + " is both empty and may be")
		}
	}

	return c.byOperation(t)
}
