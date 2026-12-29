// Package workarounds is what pandorest is told about rTorrent beyond the list of its commands: how the client is laid out, and what a real
// rTorrent does that the list cannot say. The generator and the live suites both read it.
package workarounds

import (
	"fmt"

	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
	"github.com/katbyte/pandorest/shapes"
)

// Service is the name the documents and the generated package go by.
const Service = "rtorrent"

// Services is the one client generated here: every command rTorrent offers over RPC.
var Services = []config.Service{{
	Name:     Service,
	Package:  "rtorrent",
	Output:   "sdk/rtorrent",
	Document: config.JSONRPCDocument,
	Naming:   config.OperationIDNaming,
	// a command is named as rTorrent names it and sent as it is named: d.name is c.DName. Its dots are part of its name, not groups, since a
	// group of all but the last part (d.base_path.realpath) says nothing of what a command is for; every command is in one group, as the one
	// package is
	MethodSeparator: "/",
	Ungrouped:       Service,
	// a command that changes nothing is marked so by the list (sdk/pandorest/reads.go), which the sweep calls and a caller that only reads keeps to
	ReadRole: "read",
	// the source never says what a command answers, so each answer is typed from what a real rTorrent was seen to answer
	LearnAnswers: true,
	AnswerRules:  Answers,
	Notes:        "Every command takes first what it is run on: a download's info hash, a file, peer or tracker of one, or nothing. What it answers is typed from what a real rTorrent was seen to answer.",
}}

// Answers are how what rTorrent answers is read, for the answers the live suite notes: a multicall answers a row for each download, file, peer
// or tracker of whatever the commands it is given answer, so its cells hold anything; what DHT reports depends on whether it is on; and a
// download's custom values are kept by whatever keys were set on it.
var Answers = shapes.Rules{
	AnythingEnds: map[string][]string{"d.multicall": {"[][]"}, "f.multicall": {"[][]"}, "p.multicall": {"[][]"}, "t.multicall": {"[][]"}},
	Keyed:        []string{"dht.statistics", "d.custom.items"},
}

// All are the fixes for what the list of commands cannot say.
var All = []workarounds.Workaround{
	legacyNames{},
}

// legacyNames gives the old name of a command a method of its own where it makes the same Go name as the command it stands for.
type legacyNames struct{}

// legacy are the old names that clash, by the command each stands for.
var legacy = map[string]string{
	"d.directory_base.set": "DDirectoryBaseSetLegacy",
}

func (legacyNames) Name() string    { return Service + "-legacy-names" }
func (legacyNames) Service() string { return Service }
func (legacyNames) Bug() string {
	return "rTorrent keeps old names for some commands, and d.directory_base.set makes the same Go name as d.directory.base.set, which it stands for"
}

func (legacyNames) Apply(spec *openapi.Spec) error {
	for command, name := range legacy {
		item := spec.Paths[command]
		if item == nil || item.Call == nil {
			return fmt.Errorf("%s is no longer a command, so needs no name of its own", command)
		}
		if item.Call.Name != "" {
			return fmt.Errorf("%s is already named %s", command, item.Call.Name)
		}
		item.Call.Name = name
	}

	return nil
}
