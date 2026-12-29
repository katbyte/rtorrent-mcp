package main

// source.go reads the commands rTorrent registers from its C++ source: each one's name, what its first argument names (nothing, a download, a
// file, a peer or a tracker), what it takes after that, whether it is offered over RPC, and whether rTorrent lets a caller it does not trust run
// it. Nothing is run: the registration macros are expanded as the preprocessor would, and a name the reader cannot work out is an error unless
// it is excused by name in leftOut.

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// target is what a command's first argument names.
type target string

const (
	onNothing  target = ""         // the first argument is empty: system.client_version
	onDownload target = "download" // a download's info hash: d.name
	onFile     target = "file"     // a download's hash and a file's index, hash:f0
	onFileItr  target = "file_itr" // a download's hash and a place in its file tree, as f.multicall hands one
	onPeer     target = "peer"     // a download's hash and a peer's id, hash:p<id>
	onTracker  target = "tracker"  // a download's hash and a tracker's index, hash:t0
)

// takes is what a command takes after its first argument.
type takes string

const (
	takesObject takes = "object" // one value of any kind, or nothing: what the slot does with it is its own
	takesValue  takes = "value"  // a number
	takesKB     takes = "kb"     // a number of kilobytes
	takesString takes = "string" // text
	takesList   takes = "list"   // any number of values, each its own argument
)

// command is one command as its registration declares it.
type command struct {
	Name string
	On   target
	// Takes is what follows the first argument. Ignores, for a command that takes an object, says its slot never reads it: d.name takes
	// nothing past the download
	Takes   takes
	Ignores bool
	// Void says the slot answers nothing, which rTorrent sends as 0
	Void bool
	// Public says the command is offered over RPC; Safe that a caller rTorrent does not trust may run it, which is how rTorrent marks a
	// command that only reads
	Public bool
	Safe   bool
	// Alias is the command a redirect calls in its place
	Alias string
	// Deprecated says rTorrent makes the command only when it is started with -D, for configs written for older releases
	Deprecated bool
	// Source is where the command is registered, file and line
	Source string
}

// macro is a #define: its parameters and body, with the lines continued by a backslash joined.
type macro struct {
	Params []string
	Body   string
	File   string
	Line   int
}

// leftOut are the registrations the reader cannot name, by the file they are in and the expression the name is made from, with why each is
// left out of the document.
var leftOut = map[string]string{
	// method.insert, run from a config file or from RPC, makes a command of whatever name it is given
	"command_dynamic.cc: raw_key":            "method.insert's own work: it makes commands of the names a config file or a caller gives it",
	"command_dynamic.cc: raw_key + \".set\"": "method.insert's own work: the setter of a value it makes",
	"command_dynamic.cc: new_key":            "method.redirect's own work: it names a command for another, as a caller asks",
	// a group's commands, made by group.insert for the group it is given; builtin.go reads them for each group the built-in config makes
	"command_local.cc: \"group.\" + name + \".view\"":             "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".view.set\"":         "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.min\"":        "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.min.set\"":    "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.max\"":        "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.max.set\"":    "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.upload\"":     "a ratio group's, read for each group the built-in config makes",
	"command_local.cc: \"group.\" + name + \".ratio.upload.set\"": "a ratio group's, read for each group the built-in config makes",
	// the commands a config file's import names, marked safe as each is made
	"command_string.cc: name": "a string function marked safe by a loop over the names it registered above, each of which is read where it is registered",
}

// markedNotMade are the names rTorrent marks safe and never registers, which its mark_safe passes over without a word.
var markedNotMade = map[string]string{
	"f.frozen_path.base64_as_binary": "f.frozen_path has no base64_as_binary form, as f.path_components has",
}

// sourceFiles are the files under src/ the commands are registered in.
func sourceFiles(root string) ([]string, error) {
	var files []string
	for _, pattern := range []string{"src/command_*.cc", "src/command_helpers.h", "src/main.cc"} {
		found, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, err
		}
		files = append(files, found...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s holds no src/command_*.cc: name a checkout of rTorrent", root)
	}
	slices.Sort(files)

	return files, nil
}

// reader is what has been read so far: every macro, every command and every name marked safe.
type reader struct {
	macros   map[string]*macro
	commands map[string]*command
	// texts are the files read, for the definition of a function a slot names
	texts map[string]string
	order []string
	safe  map[string]bool
	// deprecated says the registrations being read are made only when rTorrent is started with -D
	deprecated bool
	// unread are the registrations whose name the reader could not work out and leftOut does not excuse
	unread []string
	// excused counts the registrations leftOut excused, by its key, so that a key nothing matched fails too
	excused map[string]int
}

// readSource reads every command the checkout of rTorrent at root registers, with the checkout of libtorrent at lib for the names of the
// commands it makes from libtorrent's tables.
func readSource(root, lib string) ([]*command, error) {
	files, err := sourceFiles(root)
	if err != nil {
		return nil, err
	}

	r := &reader{macros: map[string]*macro{}, commands: map[string]*command{}, safe: map[string]bool{}, excused: map[string]int{}}
	texts := map[string]string{}
	r.texts = texts
	// every file's macros first, since command_helpers.h is not the only file that defines one
	for _, f := range files {
		data, failed := os.ReadFile(f) //nolint:gosec // a file of the checkout named on the command line
		if failed != nil {
			return nil, failed
		}
		name := filepath.Base(f)
		text, failed := preprocess(name, stripComments(string(data)))
		if failed != nil {
			return nil, failed
		}
		texts[name] = r.takeMacros(name, text)
	}

	// a loop the reader knows is in a file that is no longer there has gone somewhere it does not look
	for _, l := range loops {
		if _, ok := texts[l.file]; !ok {
			return nil, fmt.Errorf("src/%s, where the reader knows a loop that makes commands, is not in the checkout", l.file)
		}
	}

	// the commands made only with -D are read on their own, and marked
	main, deprecated, err := setDeprecated(texts["main.cc"])
	if err != nil {
		return nil, err
	}
	texts["main.cc"] = main
	r.deprecated = true
	if err := r.scan("main.cc", deprecated, nil, 0); err != nil {
		return nil, err
	}
	r.deprecated = false

	for _, f := range files {
		name := filepath.Base(f)
		text, bodies, err := unroll(name, texts[name], root, lib)
		if err != nil {
			return nil, err
		}
		for _, body := range append(bodies, text) {
			if err := r.scan(name, body, nil, 0); err != nil {
				return nil, err
			}
		}
	}
	if err := r.builtin(texts["main.cc"], texts["command_local.cc"]); err != nil {
		return nil, err
	}

	var problems []string
	problems = append(problems, r.unread...)
	for key := range leftOut {
		if r.excused[key] == 0 {
			problems = append(problems, "leftOut names "+key+", which the source no longer registers: take it out")
		}
	}
	for name := range r.safe {
		_, registered := r.commands[name]
		_, known := markedNotMade[name]
		switch {
		case !registered && !known:
			problems = append(problems, "marked safe but never registered: "+name)
		case registered && known:
			problems = append(problems, "markedNotMade names "+name+", which the source now registers: take it out")
		}
	}
	for name := range markedNotMade {
		if !r.safe[name] {
			problems = append(problems, "markedNotMade names "+name+", which the source no longer marks safe: take it out")
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)

		return nil, errors.New("the source could not be read whole:\n  " + strings.Join(problems, "\n  "))
	}

	out := make([]*command, 0, len(r.order))
	for _, name := range r.order {
		c := r.commands[name]
		c.Safe = r.safe[name]
		out = append(out, c)
	}
	if err := r.resolveAliases(out); err != nil {
		return nil, err
	}

	return out, nil
}

// resolveAliases gives each redirect what the command it calls takes, since rTorrent calls that command with the redirect's arguments.
func (r *reader) resolveAliases(cmds []*command) error {
	var problems []string
	for _, c := range cmds {
		if c.Alias == "" {
			continue
		}
		to := r.commands[c.Alias]
		for seen := 0; to != nil && to.Alias != "" && seen < 8; seen++ {
			to = r.commands[to.Alias]
		}
		if to == nil {
			problems = append(problems, fmt.Sprintf("%s (%s) redirects to %s, which the source does not register", c.Name, c.Source, c.Alias))

			continue
		}
		// a redirect to a file's or a tracker's command says so in its flags; one to a download's takes the download's target
		if c.On == onNothing {
			c.On = to.On
		}
		c.Takes, c.Ignores, c.Void = to.Takes, to.Ignores, to.Void
	}
	if len(problems) > 0 {
		return errors.New("redirects to nothing:\n  " + strings.Join(problems, "\n  "))
	}

	return nil
}

// takeMacros records every #define in text and gives back the text with each one blanked, line for line, so the registrations inside a
// macro's body are read only where the macro is used.
func (r *reader) takeMacros(file, text string) string {
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "#define") {
			continue
		}
		start := i
		var full strings.Builder
		full.WriteString(strings.TrimSuffix(trimmed, "\\"))
		for strings.HasSuffix(strings.TrimRight(lines[i], " \t"), "\\") && i+1 < len(lines) {
			i++
			full.WriteString(" " + strings.TrimSuffix(strings.TrimRight(lines[i], " \t"), "\\"))
		}
		for j := start; j <= i; j++ {
			lines[j] = ""
		}

		rest := strings.TrimSpace(strings.TrimPrefix(full.String(), "#define"))
		end := strings.IndexAny(rest, "( \t")
		if end < 0 {
			continue
		}
		name := rest[:end]
		m := &macro{File: file, Line: start + 1}
		if rest[end] == '(' {
			closing := strings.IndexByte(rest, ')')
			if closing < 0 {
				continue
			}
			for p := range strings.SplitSeq(rest[end+1:closing], ",") {
				m.Params = append(m.Params, strings.TrimSpace(p))
			}
			m.Body = rest[closing+1:]
		} else {
			m.Body = rest[end:]
		}
		r.macros[name] = m
	}

	return strings.Join(lines, "\n")
}

// registers are the calls a registration ends in: rTorrent's own, which every macro expands to.
const (
	insertSlot     = "rpc::commands.insert_slot"
	createRedirect = "rpc::commands.create_redirect"
	markSafe       = "rpc::rpc.mark_safe"
)

// scan reads every registration in text, expanding the macros it uses. site is where the outermost macro was used, for the source of what it
// registers.
func (r *reader) scan(file, text string, site *string, depth int) error {
	if depth > 12 {
		return fmt.Errorf("%s: the macros nest deeper than any of rTorrent's", file)
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '"' || c == '\'' {
			i = skipQuoted(text, i)

			continue
		}
		if !isIdentStart(c) || (i > 0 && isIdent(text[i-1])) {
			continue
		}
		j := i
		for j < len(text) && (isIdent(text[j]) || text[j] == ':' || text[j] == '.') {
			j++
		}
		word := text[i:j]
		open := j
		// rTorrent's insert_slot is called with a template argument before its own
		if word == insertSlot && open < len(text) && text[open] == '<' {
			open = skipAngles(text, open)
		}
		for open < len(text) && (text[open] == ' ' || text[open] == '\t' || text[open] == '\n') {
			open++
		}
		if open >= len(text) || text[open] != '(' {
			i = j - 1

			continue
		}
		args, end, ok := splitArgs(text, open)
		if !ok {
			return fmt.Errorf("%s:%d: %s( is never closed", file, lineOf(text, i), word)
		}

		where := fmt.Sprintf("%s:%d", file, lineOf(text, i))
		if site != nil {
			where = *site
		}
		switch word {
		case insertSlot:
			r.insert(where, args)
		case createRedirect:
			r.redirect(where, args)
		case markSafe:
			if len(args) == 1 {
				if name, ok := r.key(where, args[0]); ok {
					r.safe[name] = true
				}
			}
		default:
			m, isMacro := r.macros[word]
			// every registration macro rTorrent has starts CMD; one the reader has no #define for would be passed over without a word
			if !isMacro && strings.HasPrefix(word, "CMD") {
				r.unread = append(r.unread, fmt.Sprintf("%s: %s is no macro the reader has read the #define of", where, word))
			}
			if !isMacro || !r.registers(word, 0) {
				i = j - 1

				continue
			}
			if err := r.scan(m.File, expand(m, args), &where, depth+1); err != nil {
				return err
			}
		}
		i = end
	}

	return nil
}

// expandMacros is text with every macro it uses expanded, as the preprocessor would.
func (r *reader) expandMacros(text string, depth int) string {
	if depth > 12 {
		return text
	}

	var out strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '"' || c == '\'' {
			end := skipQuoted(text, i)
			out.WriteString(text[i : end+1])
			i = end

			continue
		}
		if !isIdentStart(c) || (i > 0 && isIdent(text[i-1])) {
			out.WriteByte(c)

			continue
		}
		j := i
		for j < len(text) && isIdent(text[j]) {
			j++
		}
		m := r.macros[text[i:j]]
		if m == nil {
			out.WriteString(text[i:j])
			i = j - 1

			continue
		}
		var args []string
		if j < len(text) && text[j] == '(' {
			got, end, ok := splitArgs(text, j)
			if ok {
				args, j = got, end+1
			}
		}
		out.WriteString(r.expandMacros(expand(m, args), depth+1))
		i = j - 1
	}

	return out.String()
}

// registers reports whether a macro ends, through the macros it uses, in a registration.
func (r *reader) registers(name string, depth int) bool {
	m := r.macros[name]
	if m == nil || depth > 12 {
		return false
	}
	for _, call := range []string{insertSlot, createRedirect, markSafe} {
		if strings.Contains(m.Body, call) {
			return true
		}
	}
	for word := range identifiers(m.Body) {
		if word != name && r.macros[word] != nil && r.registers(word, depth+1) {
			return true
		}
	}

	return false
}

// insert reads rTorrent's insert_slot(key, slot, &rpc::function<target>, flags, parm, doc).
func (r *reader) insert(where string, args []string) {
	if len(args) < 4 {
		r.unread = append(r.unread, where+": insert_slot with "+strconv.Itoa(len(args))+" arguments")

		return
	}
	name, ok := r.key(where, args[0])
	if !ok {
		return
	}

	fn := strings.TrimPrefix(strings.TrimSpace(args[2]), "&")
	fn = strings.TrimPrefix(fn, "rpc::")
	base, targ, _ := strings.Cut(fn, "<")
	targ = strings.TrimSuffix(strings.TrimSpace(targ), ">")

	c := &command{Name: name, Source: where, Public: strings.Contains(args[3], "flag_public_rpc")}
	switch base {
	case "command_base_call":
		c.Takes = takesObject
	case "command_base_call_value":
		c.Takes = takesValue
	case "command_base_call_value_kb":
		c.Takes = takesKB
	case "command_base_call_string":
		c.Takes = takesString
	case "command_base_call_list":
		c.Takes = takesList
	default:
		r.unread = append(r.unread, fmt.Sprintf("%s: %s is called through %s, which the reader does not know", where, name, base))

		return
	}
	switch strings.ReplaceAll(targ, " ", "") {
	case "rpc::target_type", "target_type":
		c.On = onNothing
	case "core::Download*":
		c.On = onDownload
	case "torrent::File*":
		c.On = onFile
	case "torrent::FileListIterator*":
		c.On = onFileItr
	case "torrent::Peer*":
		c.On = onPeer
	case "torrent::tracker::Tracker*":
		c.On = onTracker
	default:
		r.unread = append(r.unread, fmt.Sprintf("%s: %s is called on %s, which the reader does not know", where, name, targ))

		return
	}

	slot := strings.TrimSpace(args[1])
	c.Void = strings.HasPrefix(slot, "object_convert_void(")
	if c.Takes == takesObject {
		// a file's own macro may hide where the slot reads its argument: CG_GROUP_AT() in command_groups.cc
		c.Ignores = r.ignoresArgument(r.expandMacros(slot, 0))
	}
	r.add(c)
}

// redirect reads rTorrent's create_redirect(from, to, flags): a command that calls another.
func (r *reader) redirect(where string, args []string) {
	if len(args) != 3 {
		r.unread = append(r.unread, where+": create_redirect with "+strconv.Itoa(len(args))+" arguments")

		return
	}
	from, ok := r.key(where, args[0])
	if !ok {
		return
	}
	to, ok := r.key(where, args[1])
	if !ok {
		return
	}

	c := &command{Name: from, Alias: to, Source: where, Public: strings.Contains(args[2], "flag_public_rpc")}
	switch {
	case strings.Contains(args[2], "flag_file_target"):
		c.On = onFile
	case strings.Contains(args[2], "flag_tracker_target"):
		c.On = onTracker
	}
	r.add(c)
}

// add keeps a command, the last registration of a name winning as it does in rTorrent's map.
func (r *reader) add(c *command) {
	c.Deprecated = r.deprecated
	if _, seen := r.commands[c.Name]; !seen {
		r.order = append(r.order, c.Name)
	}
	r.commands[c.Name] = c
}

// key is the name a registration gives, which must be text written out in the source: one string, or several side by side as the
// preprocessor joins them. Any other is unread, unless leftOut excuses it.
func (r *reader) key(where, expr string) (string, bool) {
	expr = strings.TrimSpace(expr)
	var out strings.Builder
	for rest := expr; rest != ""; rest = strings.TrimSpace(rest) {
		if rest[0] != '"' {
			// excused by the file the registration is written in, not the file of a macro it goes through
			site, _, _ := strings.Cut(where, ":")
			lookup := site + ": " + strings.Join(strings.Fields(expr), " ")
			if _, ok := leftOut[lookup]; ok {
				r.excused[lookup]++
			} else {
				r.unread = append(r.unread, fmt.Sprintf("%s: a name made from %s, which is not text the source writes out", where, expr))
			}

			return "", false
		}
		end := skipQuoted(rest, 0)
		text, err := strconv.Unquote(rest[:end+1])
		if err != nil {
			r.unread = append(r.unread, fmt.Sprintf("%s: %s is not a string the reader can read: %v", where, rest[:end+1], err))

			return "", false
		}
		out.WriteString(text)
		// a std::string joined to text, which is what a loop's name becomes once it is written out
		rest = strings.TrimPrefix(strings.TrimSpace(rest[end+1:]), "+")
	}

	return out.String(), true
}

// ignoresArgument reports whether a command's slot never reads the argument after its target: a lambda whose second parameter has no name, a
// bind that hands on no second placeholder, or a function whose definition leaves its second parameter unnamed or unused.
func (r *reader) ignoresArgument(slot string) bool {
	slot = strings.TrimSpace(slot)
	if inner, ok := strings.CutPrefix(slot, "object_convert_void("); ok {
		slot = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(inner), ")"))
	}

	switch {
	case strings.HasPrefix(slot, "["):
		open := strings.IndexByte(slot, '(')
		if open < 0 {
			return false
		}
		params, _, ok := splitArgs(slot, open)
		if !ok || len(params) < 2 {
			return len(params) < 2
		}

		return unnamed(params[1])
	case functionName.MatchString(slot):
		params, ok := r.parameters(strings.TrimPrefix(slot, "&"))
		if !ok || len(params) < 2 {
			return ok
		}

		return unnamed(params[1])
	}

	return !strings.Contains(slot, "_2")
}

// functionName is a slot that is a function itself, &apply_cat, which is handed the target and the argument.
var functionName = regexp.MustCompile(`^&?[A-Za-z_][A-Za-z0-9_]*(::[A-Za-z_][A-Za-z0-9_]*)*$`)

// unnamed reports whether a parameter is a type alone, or one marked unused: what a slot does not read.
func unnamed(param string) bool {
	if strings.Contains(param, "[[maybe_unused]]") {
		return true
	}
	words := strings.Fields(strings.NewReplacer("&", " ", "*", " ").Replace(param))

	return len(words) <= 1 || (len(words) == 2 && words[0] == "const")
}

// parameters are the parameters of the function name is defined as in the files read, its return type on the line before as rTorrent writes
// it; false where no file defines it, which is taken as a function that reads all it is given.
func (r *reader) parameters(name string) ([]string, bool) {
	name = name[strings.LastIndex(name, ":")+1:]
	at := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `\(`)
	for _, file := range slices.Sorted(maps.Keys(r.texts)) {
		text := r.texts[file]
		loc := at.FindStringIndex(text)
		if loc == nil {
			continue
		}
		params, _, ok := splitArgs(text, loc[1]-1)

		return params, ok
	}

	return nil, false
}

// expand is a macro's body with each parameter replaced by what it was given, as the preprocessor does it: whole words only.
func expand(m *macro, args []string) string {
	if len(m.Params) == 0 {
		return m.Body
	}
	given := map[string]string{}
	for i, p := range m.Params {
		if i < len(args) {
			given[p] = strings.TrimSpace(args[i])
		}
	}

	var out strings.Builder
	body := m.Body
	for i := 0; i < len(body); {
		c := body[i]
		if c == '"' || c == '\'' {
			end := skipQuoted(body, i)
			out.WriteString(body[i : end+1])
			i = end + 1

			continue
		}
		if isIdentStart(c) {
			j := i
			for j < len(body) && isIdent(body[j]) {
				j++
			}
			word := body[i:j]
			if v, ok := given[word]; ok {
				out.WriteString(v)
			} else {
				out.WriteString(word)
			}
			i = j

			continue
		}
		out.WriteByte(c)
		i++
	}

	return out.String()
}

// splitArgs splits the arguments of the call whose ( is at open, at the commas outside any brackets and quotes, and says where its ) is.
func splitArgs(text string, open int) (args []string, end int, ok bool) {
	depth := 0
	start := open + 1
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '"', '\'':
			i = skipQuoted(text, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				if part := strings.TrimSpace(text[start:i]); part != "" || len(args) > 0 {
					args = append(args, part)
				}

				return args, i, true
			}
		case ',':
			if depth == 1 {
				args = append(args, strings.TrimSpace(text[start:i]))
				start = i + 1
			}
		}
	}

	return nil, 0, false
}

// skipAngles is where the template argument list at text[open] ends: just past its closing >.
func skipAngles(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}

	return len(text)
}

// skipQuoted is where the string or character that opens at text[i] closes.
func skipQuoted(text string, i int) int {
	quote := text[i]
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case quote:
			return j
		}
	}

	return len(text) - 1
}

// stripComments blanks every comment, keeping the lines where they were and the strings as they are.
func stripComments(text string) string {
	out := []byte(text)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '"' || out[i] == '\'':
			i = skipQuoted(text, i)
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '*':
			for ; i < len(out) && (out[i] != '*' || i+1 >= len(out) || out[i+1] != '/'); i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
			if i+1 < len(out) {
				out[i], out[i+1] = ' ', ' '
				i++
			}
		}
	}

	return string(out)
}

// identifiers are the words of text that could name a macro.
func identifiers(text string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for i := 0; i < len(text); i++ {
			if !isIdentStart(text[i]) || (i > 0 && isIdent(text[i-1])) {
				continue
			}
			j := i
			for j < len(text) && isIdent(text[j]) {
				j++
			}
			if !yield(text[i:j]) {
				return
			}
			i = j
		}
	}
}

// lineOf is the line text[i] is on, counting from 1.
func lineOf(text string, i int) int { return strings.Count(text[:i], "\n") + 1 }

func isIdentStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isIdent(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }
