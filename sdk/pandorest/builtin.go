package main

// builtin.go reads the commands rTorrent makes when it starts, from the config it runs before any of its user's: written in main.cc as
// text, one command per line, so read as rTorrent reads it. Only two of its commands make others: method.insert, read by the rules
// command_dynamic.cc follows, and group.insert, read from command_local.cc's group_insert with the group's name in place.

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// builtinCall is where main.cc runs its built-in config.
const builtinCall = "rpc::parse_command_multiple"

// builtin reads the built-in config in main and the commands it makes, with group_insert read from local.
func (r *reader) builtin(main, local string) error {
	at := strings.Index(main, builtinCall)
	if at < 0 {
		return fmt.Errorf("main.cc no longer runs a built-in config through %s", builtinCall)
	}
	open := strings.IndexByte(main[at:], '(') + at
	args, _, ok := splitArgs(main, open)
	if !ok || len(args) != 2 {
		return fmt.Errorf("main.cc:%d: %s( is not called with a target and the config", lineOf(main, at), builtinCall)
	}
	config, ok := literal(args[1], nil)
	if !ok {
		return fmt.Errorf("main.cc:%d: the built-in config is not text the source writes out", lineOf(main, at))
	}
	where := fmt.Sprintf("main.cc:%d", lineOf(main, at))

	for line := range strings.SplitSeq(config, "\n") {
		cmd, rest, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		cmd = strings.TrimSpace(cmd)
		fields := strings.Split(rest, ",")
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}

		switch {
		case cmd == "method.insert" && len(fields) >= 2:
			r.method(fields[0], fields[1], where)
		case cmd == "method.insert.c_simple" && len(fields) >= 1:
			r.method(fields[0], "simple|const", where)
		case cmd == "group.insert" && len(fields) >= 2:
			if err := r.group(local, fields[0], where); err != nil {
				return err
			}
		case strings.HasPrefix(cmd, "method.insert") || strings.HasPrefix(cmd, "method.redirect"):
			r.unread = append(r.unread, fmt.Sprintf("%s: the built-in config makes a command with %s, which the reader does not follow", where, cmd))
		}
	}

	return nil
}

// methodTypes are the kinds of command method.insert makes, as its flags name them.
var methodTypes = []string{"simple", "multi", "value", "bool", "string", "list"}

// method is a command as method.insert makes it from a name and its flags: the command, which takes whatever it is called with, and, for one
// that holds a value and is not const, the .set that changes it. private keeps both off RPC.
func (r *reader) method(name, flags, where string) {
	set := strings.Split(flags, "|")
	typ := ""
	for _, t := range set {
		if slices.Contains(methodTypes, t) {
			typ = t
		}
	}
	if typ == "" {
		r.unread = append(r.unread, fmt.Sprintf("%s: method.insert of %s with flags %q, which name no kind of command", where, name, flags))

		return
	}
	public := !slices.Contains(set, "private")
	function := typ == "simple" || typ == "multi"

	r.add(&command{Name: name, On: onNothing, Takes: takesObject, Ignores: !function, Public: public, Source: where})
	if function || slices.Contains(set, "const") {
		return
	}
	setter := &command{Name: name + ".set", On: onNothing, Public: public, Void: true, Source: where}
	switch typ {
	case "bool", "value":
		setter.Takes = takesValue
	case "string":
		setter.Takes = takesString
	default:
		setter.Takes = takesList
	}
	r.add(setter)
}

// group is what group.insert makes of a group: the commands group_insert has method.insert make, and the names it marks safe, with the group's
// name where group_insert writes it.
func (r *reader) group(local, group, where string) error {
	at := strings.Index(local, "\ngroup_insert(")
	if at < 0 {
		return errors.New("command_local.cc no longer defines group_insert, which the built-in config's group.insert runs")
	}
	body := strings.IndexByte(local[at:], '{') + at
	_, end, ok := splitArgs(local, body)
	if !ok {
		return fmt.Errorf("command_local.cc:%d: group_insert's body is never closed", lineOf(local, at))
	}
	text := local[body:end]
	vars := map[string]string{"name": group}

	made := 0
	for _, call := range calls(text, "rpc::commands.call") {
		if len(call) != 2 || strings.TrimSpace(call[0]) != `"method.insert"` {
			continue
		}
		inner := strings.TrimSpace(call[1])
		open := strings.IndexByte(inner, '(')
		if open < 0 || strings.TrimSpace(inner[:open]) != "rpc::create_object_list" {
			return fmt.Errorf("command_local.cc: group_insert calls method.insert with %s, which the reader does not follow", inner)
		}
		args, _, ok := splitArgs(inner, open)
		if !ok || len(args) < 2 {
			return fmt.Errorf("command_local.cc: group_insert calls method.insert with %s, which the reader does not follow", inner)
		}
		name, okName := literal(args[0], vars)
		flags, okFlags := literal(args[1], vars)
		if !okName || !okFlags {
			return fmt.Errorf("command_local.cc: group_insert names a command %s with %s, which the reader cannot work out", args[0], args[1])
		}
		r.method(name, flags, where)
		made++
	}
	for _, call := range calls(text, markSafe) {
		if len(call) != 1 {
			continue
		}
		name, ok := literal(call[0], vars)
		if !ok {
			return fmt.Errorf("command_local.cc: group_insert marks %s safe, which the reader cannot work out", call[0])
		}
		r.safe[name] = true
	}
	if made == 0 {
		return errors.New("command_local.cc: group_insert makes no command the reader can see")
	}

	return nil
}

// calls are the arguments of every call of fn in text.
func calls(text, fn string) [][]string {
	var out [][]string
	for from := 0; ; {
		at := strings.Index(text[from:], fn+"(")
		if at < 0 {
			return out
		}
		at += from
		args, end, ok := splitArgs(text, at+len(fn))
		if !ok {
			return out
		}
		out = append(out, args)
		from = end
	}
}

// literal is the text an expression makes from strings written out, side by side or joined with +, and the variables in vars; false for any
// other.
func literal(expr string, vars map[string]string) (string, bool) {
	var out strings.Builder
	rest := strings.TrimSpace(expr)
	for rest != "" {
		switch rest[0] {
		case '"':
			end := skipQuoted(rest, 0)
			text, err := strconv.Unquote(rest[:end+1])
			if err != nil {
				return "", false
			}
			out.WriteString(text)
			rest = rest[end+1:]
		case '+':
			rest = rest[1:]
		default:
			j := 0
			for j < len(rest) && isIdent(rest[j]) {
				j++
			}
			v, ok := vars[rest[:j]]
			if j == 0 || !ok {
				return "", false
			}
			out.WriteString(v)
			rest = rest[j:]
		}
		rest = strings.TrimSpace(rest)
	}

	return out.String(), true
}
