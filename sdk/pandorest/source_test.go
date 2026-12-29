package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// edit is one change to a file of the made-up checkouts: find replaced by with, or the whole file written as with where find is empty, or
// the file removed where both are.
type edit struct {
	file, find, with string
}

// checkout copies the made-up checkouts of rTorrent and libtorrent under testdata into a folder of the test's own, changed as edits say, and
// gives back where each is.
func checkout(t *testing.T, edits ...edit) (rtorrent, libtorrent string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	for _, e := range edits {
		path := filepath.Join(dir, e.file)
		if e.find == "" && e.with == "" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			continue
		}
		text := e.with
		if e.find != "" {
			data, err := os.ReadFile(path) //nolint:gosec // a file the test copied
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), e.find) {
				t.Fatalf("%s has no %q to change", e.file, e.find)
			}
			text = strings.Replace(string(data), e.find, e.with, 1)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil { //nolint:gosec // a file the test copied
			t.Fatal(err)
		}
	}

	return filepath.Join(dir, "rtorrent"), filepath.Join(dir, "libtorrent")
}

// summary is a command as a line of what the reader made of it, for a test to compare.
func summary(c *command) string {
	parts := []string{"on " + string(c.On), string(c.Takes)}
	if c.On == onNothing {
		parts[0] = "on nothing"
	}
	for _, flag := range []struct {
		set  bool
		name string
	}{{c.Ignores, "ignores"}, {c.Void, "void"}, {!c.Public, "private"}, {c.Safe, "safe"}, {c.Deprecated, "deprecated"}} {
		if flag.set {
			parts = append(parts, flag.name)
		}
	}
	if c.Alias != "" {
		parts = append(parts, "for "+c.Alias)
	}

	return strings.Join(parts, " ") + " @" + c.Source
}

// Every command the made-up checkout registers is read as rTorrent registers it: through its macros, the preprocessor's choices, its loops,
// its built-in config and its redirects, and those it makes only with -D marked.
func TestTheSourceIsReadAsRTorrentRegistersIt(t *testing.T) {
	t.Parallel()

	cmds, err := readSource("testdata/rtorrent", "testdata/libtorrent")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range cmds {
		got[c.Name] = summary(c)
	}

	want := map[string]string{
		// a lambda whose second parameter has no name, or a type alone, reads nothing past the download
		"d.name":    "on download object ignores safe @command_download.cc:20",
		"d.custom1": "on download object ignores @command_download.cc:21",
		// a function, read from its definition: one that names its argument reads it, one marked unused does not
		"d.views.has": "on download object @command_download.cc:22",
		"d.erase":     "on download object ignores @command_download.cc:23",
		// a bind reads the argument where it hands on the second placeholder
		"d.size_bytes":          "on download object ignores safe @command_download.cc:24",
		"d.tracker.send_scrape": "on download object @command_download.cc:25",
		"d.priority.set":        "on download value void @command_download.cc:26",
		"d.custom":              "on download string @command_download.cc:27",
		"f.multicall":           "on download list @command_download.cc:28",
		// a file's own macro, and the private setter it makes
		"d.mode":     "on download object ignores @command_download.cc:29",
		"d.mode.set": "on download value private @command_download.cc:29",
		"d.start":    "on nothing object @command_download.cc:31",
		// each kind of target
		"f.path":     "on file object ignores safe @command_file.cc:3",
		"fi.is_file": "on file_itr object ignores @command_file.cc:4",
		"f.path_old": "on file object ignores for f.path @command_file.cc:6",
		"p.address":  "on peer object ignores @command_peer.cc:3",
		"t.url":      "on tracker object ignores @command_tracker.cc:7",
		// the preprocessor's choices: the #else of a switch the file turns off, and what the release build is built with
		"choke_group.size":   "on nothing object ignores @command_groups.cc:11",
		"choke_group.up.max": "on nothing object @command_groups.cc:13",
		"system.listMethods": "on nothing object ignores @command_network.cc:10",
		// a number of kilobytes, and a variable's getter and setter
		"throttle.global_up.max_rate.set_kb": "on nothing kb void @command_network.cc:3",
		"method.use_intermediate":            "on nothing object ignores @command_dynamic.cc:11",
		"method.use_intermediate.set":        "on nothing value @command_dynamic.cc:11",
		// the loops, once per name in their tables, and what is run for the first name alone
		"ui.color.title":                   "on nothing object ignores @command_ui.cc:23",
		"ui.color.alarm.set":               "on nothing string @command_ui.cc:19",
		"system.sockets.generic.size":      "on nothing object ignores safe @command_system.cc:11",
		"system.sockets.generic.min_alloc": "on nothing object ignores safe @command_system.cc:14",
		"system.sockets.rpc.size":          "on nothing object ignores safe @command_system.cc:11",
		"system.sockets.rpc.max_alloc.set": "on nothing value void @command_system.cc:18",
		"cat":                              "on nothing object @command_ui.cc:13",
		"false":                            "on nothing object ignores @command_ui.cc:14",
		"print":                            "on nothing object @command_ui.cc:15",
		// redirects, which take what the command they call takes
		"system.shutdown": "on nothing object ignores private for system.shutdown.normal @command_system.cc:4",
		"ratio.min":       "on nothing object ignores for group.seeding.ratio.min @main.cc:13",
		"scgi_port":       "on nothing string private for network.scgi.open_port @main.cc:14",
		// only with -D
		"network.port_range": "on nothing object ignores deprecated for network.listen.port.range @main.cc:17",
		"execute2":           "on nothing object deprecated @main.cc:18",
		// the built-in config, and the group it makes
		"event.download.finished":      "on nothing object @main.cc:3",
		"view.hidden_count":            "on nothing object ignores private @main.cc:3",
		"view.hidden_count.set":        "on nothing value void private @main.cc:3",
		"group.insert_persistent_view": "on nothing object @main.cc:3",
		"group.seeding.ratio.enable":   "on nothing object @main.cc:3",
		"group.seeding.view":           "on nothing object ignores safe @main.cc:3",
		"group.seeding.view.set":       "on nothing string void safe @main.cc:3",
		"group.seeding.ratio.min.set":  "on nothing value void safe @main.cc:3",
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s is read as\n  %s\nwant\n  %s", name, got[name], w)
		}
	}

	// what the release build leaves out is no command at all
	for _, name := range []string{"lua.execute", "network.scgi.open_systemd_only", "system.listMethods.never"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is read, though the release build leaves it out", name)
		}
	}
	if len(got) != 60 {
		t.Errorf("read %d commands, want 60", len(got))
	}
}

// Each thing the reader cannot follow, or that has changed since it was taught, is an error naming it, rather than a list quietly short.
func TestWhatTheReaderCannotFollowIsAnError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		edits []edit
		want  string
	}{
		{"a name the source works out", []edit{{"rtorrent/src/command_peer.cc", `"p.address"`, `peer_prefix + ".address"`}}, `a name made from peer_prefix + ".address"`},
		{"text that does not read", []edit{{"rtorrent/src/command_peer.cc", `"p.address"`, `"p.\q"`}}, "is not a string the reader can read"},
		{"a name excused that is gone", []edit{{"rtorrent/src/command_dynamic.cc", `  CMD2_ANY(raw_key, std::bind(&get, raw_key));`, ""}}, "leftOut names command_dynamic.cc: raw_key, which the source no longer registers"},
		{"a name marked safe and never made", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  rpc::rpc.mark_safe(\"p.ghost\");\n"}}, "marked safe but never registered: p.ghost"},
		{"a known quirk that is fixed", []edit{{"rtorrent/src/command_file.cc", "  CMD2_REDIRECT_FILE", "  CMD2_FILE(\"f.frozen_path.base64_as_binary\", [](auto* file, auto) { return file->path(); });\n  CMD2_REDIRECT_FILE"}}, "which the source now registers"},
		{"a known quirk that is gone", []edit{{"rtorrent/src/command_file.cc", `  rpc::rpc.mark_safe("f.frozen_path.base64_as_binary");`, ""}}, "which the source no longer marks safe"},
		{"a redirect to nothing", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  CMD2_REDIRECT(\"p.addr\", \"p.ghost\");\n"}}, "p.addr (command_peer.cc:3) redirects to p.ghost"},
		{"a redirect of too few arguments", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  rpc::commands.create_redirect(\"p.addr\", \"p.address\");\n"}}, "create_redirect with 2 arguments"},
		{"a registration of too few arguments", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  rpc::commands.insert_slot<int>(\"p.x\", slot);\n"}}, "insert_slot with 2 arguments"},
		{"a way of calling a slot it does not know", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  rpc::commands.insert_slot<int>(\"p.x\", slot, &rpc::command_base_call_map<torrent::Peer*>, rpc::CommandMap::flag_public_rpc, NULL, NULL);\n"}}, "is called through command_base_call_map"},
		{"a target it does not know", []edit{{"rtorrent/src/command_peer.cc", "initialize_command_peer() {\n", "initialize_command_peer() {\n  rpc::commands.insert_slot<int>(\"p.x\", slot, &rpc::command_base_call<torrent::Chunk*>, rpc::CommandMap::flag_public_rpc, NULL, NULL);\n"}}, "is called on torrent::Chunk*"},
		{"a call never closed", []edit{{"rtorrent/src/command_peer.cc", "{ return peer->address(); });\n}", "{ return peer->address(); }"}}, "is never closed"},
		{"a condition the build does not say", []edit{{"rtorrent/src/command_peer.cc", "void", "#ifdef HAVE_GEOIP\n#endif\nvoid"}}, "#ifdef HAVE_GEOIP, which build does not say"},
		{"an #elif", []edit{{"rtorrent/src/command_peer.cc", "void", "#ifdef HAVE_LUA\n#elif 1\n#endif\nvoid"}}, "#elif, which the reader does not follow"},
		{"an #else alone", []edit{{"rtorrent/src/command_peer.cc", "void", "#else\nvoid"}}, "#else outside any #if"},
		{"an #endif alone", []edit{{"rtorrent/src/command_peer.cc", "void", "#endif\nvoid"}}, "#endif outside any #if"},
		{"an #if never closed", []edit{{"rtorrent/src/command_peer.cc", "void", "#if 1\nvoid"}}, "an #if is never closed"},
		{"the -D block never closed", []edit{{"rtorrent/src/main.cc", "  }\n\n  return 0;\n}", ""}}, "the block of deprecated commands is never closed"},
		{"a loop that changed", []edit{{"rtorrent/src/command_ui.cc", "color_id < display::RCOLOR_MAX;", "color_id < display::RCOLOR_LAST;"}}, "no loop starts"},
		{"a loop that names its name another way", []edit{{"rtorrent/src/command_system.cc", "    auto category_name = \"system.sockets.\" + torrent::option_to_str_or_throw(torrent::OPTION_SOCKET_CATEGORY, i);\n\n    CMD_ANY", "    auto category_name = socket_name(i);\n\n    CMD_ANY"}}, "no longer names its name"},
		{"a loop with no block for its first name", []edit{{"rtorrent/src/command_system.cc", "    if (i == 0) {\n      CMD_ANY      (category_name + \".min_alloc\", [](auto, auto) { return generic_min(); });\n      continue;\n    }", ""}}, `no longer has "if (i == 0) {"`},
		{"a first block that goes on", []edit{{"rtorrent/src/command_system.cc", "return generic_min(); });\n      continue;", "return generic_min(); });"}}, "no longer ends in continue"},
		{"a loop never closed", []edit{{"rtorrent/src/command_ui.cc", "      return control->object_storage()->get_str(display::color_vars[color_id]);\n    });\n  }\n}", "      return control->object_storage()->get_str(display::color_vars[color_id]);\n    });\n"}}, "the loop is never closed"},
		{"a loop's file gone", []edit{{"rtorrent/src/command_ui.cc", "", ""}}, "src/command_ui.cc, where the reader knows a loop"},
		{"a colour table gone", []edit{{"rtorrent/src/display/color_map.h", "", ""}}, "color_map.h"},
		{"a colour table renamed", []edit{{"rtorrent/src/display/color_map.h", "color_vars{", "colour_vars{"}}, `no "color_vars{"`},
		{"a colour table never closed", []edit{{"rtorrent/src/display/color_map.h", "};", ""}}, "is never closed"},
		{"a colour table with nothing in it", []edit{{"rtorrent/src/display/color_map.h", "", "color_vars{ };\n"}}, "holds no names"},
		{"a kind of socket added to one table", []edit{{"libtorrent/src/torrent/runtime/socket_manager.h", "= 2;", "= 3;"}}, "libtorrent counts 3 kinds of socket and names 2"},
		{"no count of kinds of socket", []edit{{"libtorrent/src/torrent/runtime/socket_manager.h", "category_count     = 2", "categories = 2"}}, "no category_count"},
		{"no header of kinds of socket", []edit{{"libtorrent/src/torrent/runtime/socket_manager.h", "", ""}}, "socket_manager.h"},
		{"no built-in config", []edit{{"rtorrent/src/main.cc", "rpc::parse_command_multiple", "rpc::parse_nothing"}}, "no longer runs a built-in config"},
		{"a built-in config that is not text", []edit{{"rtorrent/src/main.cc", "(rpc::make_target(),", "(rpc::make_target(), config_text,"}}, "is not called with a target and the config"},
		{"a built-in config that makes a redirect", []edit{{"rtorrent/src/main.cc", `"group.insert = seeding,seeding\n"`, `"group.insert = seeding,seeding\n" "method.redirect = a,b\n"`}}, "makes a command with method.redirect"},
		{"a built-in command of no kind", []edit{{"rtorrent/src/main.cc", "value|private", "private"}}, `flags "private", which name no kind of command`},
		{"a registration macro never defined", []edit{{"rtorrent/src/command_peer.cc", "CMD2_PEER(", "CMD2_PEER_NEW("}}, "CMD2_PEER_NEW is no macro the reader has read the #define of"},
		{"no group_insert", []edit{{"rtorrent/src/command_local.cc", "group_insert(const", "group_add(const"}}, "group_insert"},
	} {
		rt, lib := checkout(t, tc.edits...)
		_, err := readSource(rt, lib)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}

	// no checkout at all
	if _, err := readSource(t.TempDir(), "testdata/libtorrent"); err == nil || !strings.Contains(err.Error(), "name a checkout of rTorrent") {
		t.Errorf("an empty folder: %v", err)
	}
	if _, err := readSource("testdata/rtorrent", ""); err == nil || !strings.Contains(err.Error(), "name a checkout of libtorrent too") {
		t.Errorf("no libtorrent: %v", err)
	}
}

// The list of methods offers a caller only what it can call, each command's arguments in the order rTorrent takes them.
func TestTheListOffersOnlyWhatACallerCanCall(t *testing.T) {
	t.Parallel()

	cmds, err := readSource("testdata/rtorrent", "testdata/libtorrent")
	if err != nil {
		t.Fatal(err)
	}
	list := listOf(cmds)

	for _, name := range []string{"d.mode.set", "system.shutdown", "view.hidden_count", "network.port_range", "execute2", "fi.is_file"} {
		if _, ok := list[name]; ok {
			t.Errorf("%s is offered, though no caller can count on it", name)
		}
	}

	argsOf := func(name string) string {
		m := list[name]
		if m == nil {
			return "missing"
		}
		var out []string
		for _, a := range m.Accepts {
			req := "optional"
			if a.Required != nil && *a.Required {
				req = "required"
			}
			out = append(out, fmt.Sprintf("%s %s %s", a.Name, a.Type, req))
		}

		return strings.Join(out, ", ")
	}
	for name, want := range map[string]string{
		"system.client_version":              "target string required",
		"d.name":                             "download string required",
		"d.views.has":                        "download string required, argument  optional",
		"d.priority.set":                     "download string required, value integer required",
		"throttle.global_up.max_rate.set_kb": "target string required, kilobytes integer required",
		"d.custom":                           "download string required, value string required",
		"f.multicall":                        "download string required, arguments array optional",
		"f.path":                             "file string required",
		"p.address":                          "peer string required",
		"t.url":                              "tracker string required",
	} {
		if got := argsOf(name); got != want {
			t.Errorf("%s takes %q, want %q", name, got, want)
		}
	}

	for name, want := range map[string]string{
		"d.name":                             "Run on a download.",
		"d.priority.set":                     "Run on a download. Takes a number. Answers nothing.",
		"throttle.global_up.max_rate.set_kb": "Run on nothing, or on what the target names. Takes a number of kilobytes. Answers nothing.",
		"d.custom":                           "Run on a download. Takes text.",
		"f.multicall":                        "Run on a download. Takes any number of arguments.",
		"d.views.has":                        "Run on a download. Takes one argument of any kind, or none.",
		"f.path_old":                         "Run on a download's file. Another name for f.path.",
		"p.address":                          "Run on a download's peer.",
		"t.url":                              "Run on a download's tracker.",
	} {
		if got := list[name].Description; got != want {
			t.Errorf("%s is described %q, want %q", name, got, want)
		}
	}

	if r := list["d.priority.set"].Returns; len(r) != 0 {
		t.Errorf("d.priority.set answers %v, want nothing", r)
	}
	if r := list["d.name"].Returns; len(r) != 1 || r[0].Type != "" {
		t.Errorf("d.name answers %v, want one answer of any kind", r)
	}
	if m := list["d.name"]; !m.Safe || m.Source != "command_download.cc:20" || len(m.Roles) != 1 || m.Roles[0] != readRole {
		t.Errorf("d.name is %+v, want it safe, a read and where it is registered", m)
	}
}

// A command reads when it answers something and is given nothing it reads, unless it is named as acting; one given an argument reads only
// when it is named as reading.
func TestWhichCommandsRead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		c    command
		want bool
	}{
		{command{Name: "d.name", Takes: takesObject, Ignores: true}, true},
		{command{Name: "d.start", Takes: takesObject, Ignores: true, Void: true}, false},
		{command{Name: "start_tied", Takes: takesObject, Ignores: true}, false},
		{command{Name: "d.views.has", Takes: takesObject}, true},
		{command{Name: "d.erase", Takes: takesObject}, false},
		{command{Name: "d.custom", Takes: takesString}, true},
		{command{Name: "d.custom.set", Takes: takesList}, false},
	} {
		if got := isRead(&tc.c); got != tc.want {
			t.Errorf("%s reads: %t, want %t", tc.c.Name, got, tc.want)
		}
	}
}

func TestTheReleaseIsReadFromConfigureAC(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ root, project, want string }{
		{"testdata/rtorrent", "rtorrent", "0.16.31"},
		{"testdata/libtorrent", "libtorrent", "0.16.31"},
	} {
		if got, err := release(tc.root, tc.project); err != nil || got != tc.want {
			t.Errorf("release(%s) = %q (%v), want %q", tc.root, got, err, tc.want)
		}
	}
	if _, err := release("testdata/libtorrent", "rtorrent"); err == nil || !strings.Contains(err.Error(), "is it a checkout of rtorrent?") {
		t.Errorf("libtorrent read as rTorrent: %v", err)
	}
	if _, err := release(t.TempDir(), "rtorrent"); err == nil {
		t.Error("a folder with no configure.ac has a release")
	}
}

//nolint:paralleltest // the lists of reads are swapped for the made-up checkout's
func TestSpecWritesTheList(t *testing.T) {
	acts, with := actsLikeARead, readsWithArgument
	t.Cleanup(func() { actsLikeARead, readsWithArgument = acts, with })
	actsLikeARead = map[string]string{"d.delete_tied": "deletes a .torrent file"}
	readsWithArgument = map[string]string{"d.views.has": "the name of a view"}

	dir := t.TempDir()
	var out strings.Builder
	if err := spec([]string{"testdata/rtorrent", "testdata/libtorrent"}, dir, &out); err != nil {
		t.Fatal(err)
	}
	if want := "rTorrent 0.16.31: 60 commands, 52 offered over RPC, 27 of those change nothing and 15 are safe for a caller it does not trust\n"; !strings.HasPrefix(out.String(), want) {
		t.Errorf("said %q, want %q", out.String(), want)
	}
	data, err := os.ReadFile(filepath.Join(dir, "rtorrent-methods-0.16.31.json")) //nolint:gosec // the file the test had written
	if err != nil || !strings.Contains(string(data), `"d.name": {`) {
		t.Errorf("wrote %.200s (%v)", data, err)
	}

	// a list of reads that names a command the checkout does not offer is out of date
	readsWithArgument = map[string]string{"d.ghost": "nothing"}
	if err := spec([]string{"testdata/rtorrent", "testdata/libtorrent"}, dir, &out); err == nil || !strings.Contains(err.Error(), "reads.go names d.ghost") {
		t.Errorf("a stale list of reads: %v", err)
	}
}

func TestSpecRefusesCheckoutsThatDoNotGoTogether(t *testing.T) {
	t.Parallel()

	rt, lib := checkout(t, edit{"libtorrent/configure.ac", "0.16.31", "0.16.30"})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{rt}, "name the checkouts of rTorrent and libtorrent"},
		{[]string{rt, lib}, "the checkout of rTorrent is 0.16.31 and libtorrent's is 0.16.30"},
		{[]string{lib, rt}, "is it a checkout of rtorrent?"},
		{[]string{rt, rt}, "is it a checkout of libtorrent?"},
	} {
		if err := spec(tc.args, t.TempDir(), &strings.Builder{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("spec(%v): %v, want an error saying %q", tc.args, err, tc.want)
		}
	}
}
