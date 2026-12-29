package main

// conditions.go keeps to the registrations a release build of rTorrent makes: the preprocessor's choices are made as that build makes them,
// and the commands rTorrent makes only when it is started with -D, for configs written for older releases, are set apart.

import (
	"fmt"
	"strconv"
	"strings"
)

// build is what the preprocessor is told when rTorrent is built as its release is, and the test server in testrtorrent/ is: XML-RPC
// through the tinyxml2 rTorrent carries, without Lua or systemd. A condition on any other name is an error, so a new one is decided here.
var build = map[string]bool{
	"HAVE_XMLRPC_TINYXML2": true,
	"HAVE_LUA":             false,
	"HAVE_SYSTEMD":         false,
	"HAVE_BACKTRACE":       false,
}

// conditional is one #if the preprocessor is inside: whether its lines are kept, and whether a branch of it has been taken yet.
type conditional struct {
	keep, taken, outer bool
}

// preprocess blanks the lines the build leaves out, keeping every line where it was. A condition is a name, defined or not as build says
// or as the file defines it, or a number.
func preprocess(file, text string) (string, error) {
	lines := strings.Split(text, "\n")
	values := map[string]bool{}
	var stack []conditional
	keep := true

	for i, line := range lines {
		directive, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		rest = strings.TrimSpace(rest)
		switch directive {
		case "#ifdef", "#ifndef", "#if":
			name := rest
			value, known := build[name]
			if v, ok := values[name]; ok {
				value, known = v, true
			}
			if n, err := strconv.Atoi(name); err == nil {
				value, known = n != 0, true
			}
			// a header guard names its own file, and is never defined before it
			if directive == "#ifndef" && strings.HasSuffix(name, "_H") {
				value, known = false, true
			}
			if !known {
				return "", fmt.Errorf("%s:%d: %s %s, which build does not say", file, i+1, directive, name)
			}
			if directive == "#ifndef" {
				value = !value
			}
			stack = append(stack, conditional{keep: value, taken: value, outer: keep})
			keep = keep && value
		case "#else":
			if len(stack) == 0 {
				return "", fmt.Errorf("%s:%d: #else outside any #if", file, i+1)
			}
			top := &stack[len(stack)-1]
			top.keep = !top.taken
			keep = top.outer && top.keep
		case "#elif":
			return "", fmt.Errorf("%s:%d: #elif, which the reader does not follow", file, i+1)
		case "#endif":
			if len(stack) == 0 {
				return "", fmt.Errorf("%s:%d: #endif outside any #if", file, i+1)
			}
			keep = stack[len(stack)-1].outer
			stack = stack[:len(stack)-1]
		case "#define":
			// a file's own switch, #define USE_CHOKE_GROUP 0
			if keep {
				name, value, _ := strings.Cut(rest, " ")
				if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
					values[name] = n != 0
				}
			}
		}
		if !keep || strings.HasPrefix(directive, "#if") || directive == "#else" || directive == "#endif" {
			lines[i] = ""
		}
	}
	if len(stack) > 0 {
		return "", fmt.Errorf("%s: an #if is never closed", file)
	}

	return strings.Join(lines, "\n"), nil
}

// deprecatedBlock is where main.cc makes the commands it makes only with -D.
const deprecatedBlock = `if (rpc::call_command_value("method.use_deprecated") == 1)`

// setDeprecated takes main.cc's block of commands made only with -D out of its text, line for line, and gives it back alone.
func setDeprecated(text string) (rest, block string, err error) {
	at := strings.Index(text, deprecatedBlock)
	if at < 0 {
		return text, "", nil
	}
	open := strings.IndexByte(text[at:], '{') + at
	_, end, ok := splitArgs(text, open)
	if !ok {
		return "", "", fmt.Errorf("main.cc:%d: the block of deprecated commands is never closed", lineOf(text, at))
	}

	// the block is read where it is, so its lines are counted as main.cc's; everything else is blanked from it
	return text[:at] + blank(text[at:end+1]) + text[end+1:], blank(text[:at]) + text[at:end+1] + blank(text[end+1:]), nil
}
