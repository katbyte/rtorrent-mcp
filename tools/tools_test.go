package tools

import (
	"slices"
	"strings"
	"testing"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The surface is 48 tools: 21 reads, 23 writes and 4 deletes. A tool added, removed or moved between kinds changes this on purpose, and this is where
// that is said.
func TestTheSurfaceIsTheSizeItIsSaidToBe(t *testing.T) {
	t.Parallel()

	described, err := Describe(Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, ti := range described {
		counts[ti.Kind]++
	}
	if len(described) != 48 || counts["read"] != 21 || counts["write"] != 23 || counts["delete"] != 4 {
		t.Errorf("surface = %d tools: %v, want 48: 21 reads, 23 writes and 4 deletes", len(described), counts)
	}
}

// A session reads until it is told it may do more, and a delete enabled without writes is refused rather than registering nothing without a word.
func TestASessionReadsUntilItIsToldItMayChangeOrDelete(t *testing.T) {
	t.Parallel()

	dflt := register(t, Options{})
	if len(dflt) != 21 || !slices.IsSorted(dflt) {
		t.Errorf("registered %v with nothing enabled, want every read, sorted", dflt)
	}
	for _, name := range EssentialTools {
		if !slices.Contains(dflt, name) {
			t.Errorf("essential tool %s does not exist, or is no read", name)
		}
	}

	_, err := RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()}), unreachable(t), Options{EnableDelete: true})
	if err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("deletes enabled without writes = %v", err)
	}
	if _, err := Describe(Options{EnableDelete: true}); err == nil {
		t.Error("Describe took deletes enabled without writes")
	}
	if _, err := RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, nil), nil, Options{}); err == nil || !strings.Contains(err.Error(), "no connection") {
		t.Errorf("no connection = %v", err)
	}
}

func TestEveryToolIsInExactlyOneToolset(t *testing.T) {
	t.Parallel()

	all := register(t, everything)
	seen := map[string]string{}
	for set, members := range Toolsets {
		if !slices.Contains(ToolsetOrder, set) {
			t.Errorf("toolset %s has no place in ToolsetOrder, so a listing leaves its tools out", set)
		}
		for _, m := range members {
			if !slices.Contains(all, m) {
				t.Errorf("toolset %s names %s, which is not a tool", set, m)
			}
			if prev, dup := seen[m]; dup {
				t.Errorf("%s is in both %s and %s", m, prev, set)
			}
			seen[m] = set
		}
	}
	for _, name := range all {
		if seen[name] == "" {
			t.Errorf("%s belongs to no toolset", name)
		}
	}
	if names := ToolsetNames(); !slices.Equal(names, slices.Sorted(slices.Values(ToolsetOrder))) {
		t.Errorf("toolsets %v, want %v", names, ToolsetOrder)
	}
	if families := FamilyNames(); strings.Join(families, " ") != "audit command download event file ipfilter label orphan peer ratio schedule server session setting throttle tracker view" {
		t.Errorf("families %v", families)
	}
}

// Every tool's schemas build, which a server that builds them on a tool's first call would otherwise find only then.
func TestEveryToolsSchemasBuild(t *testing.T) {
	t.Parallel()

	if err := described(everything).CheckSchemas(); err != nil {
		t.Error(err)
	}
}

// What the registry leaves uncleaned, and where it blanks what an address carries, is named by the fields the tools answer: a name no tool answers is
// left from a rename, and protects nothing.
func TestEveryAnswerNameTheCleaningIsToldOfIsOneAToolAnswers(t *testing.T) {
	t.Parallel()

	reg := described(everything)
	if unused := reg.LeaveAsIsUnused(); len(unused) > 0 {
		t.Errorf("handles names %v, which no tool answers", unused)
	}
	if unused := reg.BlankAddressesUnused(); len(unused) > 0 {
		t.Errorf("serverSaid names %v, which no tool answers", unused)
	}
}

// Every command a download is asked is one rTorrent offers, so a misspelt one fails here and not on a real rTorrent.
func TestEveryCommandADownloadIsAskedIsOneRTorrentHas(t *testing.T) {
	t.Parallel()

	known := map[string]bool{}
	for _, op := range rtorrent.Operations {
		known[op.Method] = true
	}
	for _, f := range downloadFields {
		if !known[f.command] {
			t.Errorf("%s is no command rTorrent offers", f.command)
		}
	}
}
