package main

// document.go writes the commands the source registers as the list of methods pandorest reads for a server of calls: one entry per command
// offered over RPC, its arguments in the order rTorrent takes them.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/katbyte/rtorrent-mcp/sdk/pandorest/workarounds"
)

// described is a value as the list of methods describes one: JSON Schema, with the name and whether it is needed marked on an argument.
type described struct {
	Type        string     `json:"type,omitempty"`
	Title       string     `json:"title,omitempty"`
	Description string     `json:"description,omitempty"`
	Items       *described `json:"items,omitempty"`
	Name        string     `json:"_name_,omitempty"`
	Required    *bool      `json:"_required_,omitempty"`
}

// method is one command in the list of methods.
type method struct {
	Description string       `json:"description"`
	Roles       []string     `json:"roles"`
	Accepts     []*described `json:"accepts"`
	Returns     []*described `json:"returns"`
	// Source is where the command is registered, and Safe whether rTorrent lets a caller it does not trust run it, for whoever reads the list.
	// pandorest reads neither
	Source string `json:"source"`
	Safe   bool   `json:"safe"`
}

// first is the argument every command takes first, by what it is run on: the name the generated method gives it, and what it holds.
var first = map[target]struct{ name, about string }{
	onNothing:  {"target", "what the command is run on: empty for nothing, or a download's info hash"},
	onDownload: {"download", "the download's info hash, 40 hex digits"},
	onFile:     {"file", "the download's info hash and the file's index: <hash>:f<index>"},
	onFileItr:  {"file", "the download's info hash and a place in its file tree, as f.multicall hands one"},
	onPeer:     {"peer", "the download's info hash and the peer's id: <hash>:p<id>"},
	onTracker:  {"tracker", "the download's info hash and the tracker's index: <hash>:t<index>"},
}

// what is the clause a command's description gives what it is run on.
var what = map[target]string{
	onNothing:  "Run on nothing, or on what the target names.",
	onDownload: "Run on a download.",
	onFile:     "Run on a download's file.",
	onFileItr:  "Run on a place in a download's file tree.",
	onPeer:     "Run on a download's peer.",
	onTracker:  "Run on a download's tracker.",
}

// accepts is what a command takes, in order: what it is run on, then what follows.
func accepts(c *command) []*described {
	yes, no := true, false
	head := first[c.On]
	out := []*described{{Type: "string", Title: head.name, Name: head.name, Required: &yes, Description: head.about}}

	switch c.Takes {
	case takesObject:
		if !c.Ignores {
			out = append(out, &described{Title: "argument", Name: "argument", Required: &no, Description: "what the command is given: one value of any kind, or nothing"})
		}
	case takesValue:
		out = append(out, &described{Type: "integer", Title: "value", Name: "value", Required: &yes, Description: "a number"})
	case takesKB:
		out = append(out, &described{Type: "integer", Title: "kilobytes", Name: "kilobytes", Required: &yes, Description: "a number of kilobytes"})
	case takesString:
		out = append(out, &described{Type: "string", Title: "value", Name: "value", Required: &yes, Description: "text"})
	case takesList:
		out = append(out, &described{Type: "array", Title: "arguments", Name: "arguments", Required: &no, Items: &described{}, Description: "the command's arguments, each sent as one of its own"})
	}

	return out
}

// describe is a command's description: what it is run on, what it takes, and the command it stands for where it is another's name.
func describe(c *command) string {
	parts := []string{what[c.On]}
	switch c.Takes {
	case takesValue:
		parts = append(parts, "Takes a number.")
	case takesKB:
		parts = append(parts, "Takes a number of kilobytes.")
	case takesString:
		parts = append(parts, "Takes text.")
	case takesList:
		parts = append(parts, "Takes any number of arguments.")
	case takesObject:
		if !c.Ignores {
			parts = append(parts, "Takes one argument of any kind, or none.")
		}
	}
	if c.Void {
		parts = append(parts, "Answers nothing.")
	}
	if c.Alias != "" {
		parts = append(parts, "Another name for "+c.Alias+".")
	}

	return strings.Join(parts, " ")
}

// listOf is the list of methods for the commands offered over RPC.
func listOf(cmds []*command) map[string]*method {
	out := map[string]*method{}
	for _, c := range cmds {
		// a command rTorrent does not offer over RPC, or makes only with -D, is no command a caller can count on; nor is one run on a place
		// in a download's file tree, which no target a caller sends can name (only rTorrent's own screen runs those)
		if !c.Public || c.Deprecated || c.On == onFileItr {
			continue
		}
		m := &method{Description: describe(c), Roles: []string{}, Accepts: accepts(c), Returns: []*described{}, Source: c.Source, Safe: c.Safe}
		if isRead(c) {
			m.Roles = []string{readRole}
		}
		// what a command answers is never said in the source, so it is anything until a real rTorrent is heard to answer it; one that
		// answers nothing has no answer at all
		if !c.Void {
			m.Returns = []*described{{Title: "result"}}
		}
		out[c.Name] = m
	}

	return out
}

// release is the release of the checkout of project at root, as its configure.ac names it.
func release(root, project string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "configure.ac")) //nolint:gosec // a file of the checkout named on the command line
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`AC_INIT\(\s*\[*` + project + `\]*\s*,\s*\[*([0-9][0-9.]*)\]*`).FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("%s names no release of %s in its AC_INIT: is it a checkout of %s?", filepath.Join(root, "configure.ac"), project, project)
	}

	return string(m[1]), nil
}

// writeList writes the list of methods under dir as <service>-methods-<release>.json and says where.
func writeList(dir, version string, list map[string]*method) (string, error) {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, fmt.Sprintf("%s-methods-%s.json", workarounds.Service, version))
	if err := os.WriteFile(file, append(data, '\n'), 0o600); err != nil {
		return "", err
	}

	return file, nil
}
