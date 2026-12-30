package rtorrenttest

// downloads.go is the stand-in's made-up downloads: the answers of each one's commands, and of its files', trackers' and peers', which the stand-in
// gives to the multicalls and to a command run on one of them, as rTorrent does.

import (
	"slices"
	"strconv"
	"strings"
)

// Download is a made-up download: what each of its commands answers, by name, and the same for its files, trackers and peers. A command it has no
// answer for fails the test, so a test says every answer a tool reads.
type Download struct {
	Hash string
	// Views are the views it is in beside main, which holds every download
	Views []string
	// Fields answer its own commands: "d.name": "alpha.bin". A command run with an argument is named with it, as a multicall writes it:
	// "d.custom=label"
	Fields   map[string]any
	Files    []map[string]any
	Trackers []map[string]any
	// Peers each name their own p.id, by which a command is run on one
	Peers []map[string]any
}

// Add has the stand-in hold a download, answering d.multicall2, f.multicall, t.multicall and p.multicall from it, and any command run on it or on
// one of its files, trackers or peers. A second download of the same hash takes the first one's place. Its maps are the stand-in's from then on:
// a .set run on it changes them.
func (s *Server) Add(d Download) {
	s.mu.Lock()
	defer s.mu.Unlock()

	d.Hash = strings.ToUpper(d.Hash)
	s.downloads = slices.DeleteFunc(s.downloads, func(had Download) bool { return had.Hash == d.Hash })
	s.downloads = append(s.downloads, d)
}

// held answers the commands the downloads answer: the multicalls, and a command run on a download or on something of one. It says whether it
// answered.
func (s *Server) held(method string, params []any) (v any, answered bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch method {
	case "d.multicall2":
		v, err = s.multicall(params)

		return v, true, err
	case "f.multicall", "t.multicall", "p.multicall":
		d, missing := s.download(first(params))
		if missing != nil {
			return nil, true, missing
		}
		rows := map[string][]map[string]any{"f": d.Files, "t": d.Trackers, "p": d.Peers}[method[:1]]
		// what is run on each comes after the target and a pattern, which the stand-in takes to be empty: all of them
		v, err = s.rows(method, rows, rest(params, 2))

		return v, true, err
	}

	kind, _, dotted := strings.Cut(method, ".")
	if !dotted || !slices.Contains([]string{"d", "f", "t", "p"}, kind) {
		return nil, false, nil
	}
	hash, item, _ := strings.Cut(str(first(params)), ":")
	d, err := s.download(hash)
	if err != nil {
		return nil, true, err
	}
	key := method
	if args := rest(params, 1); len(args) > 0 {
		key += "=" + text(args)
	}

	var fields map[string]any
	switch {
	case kind == "d" && item == "":
		fields = d.Fields
	case kind != "d" && item != "" && item[:1] == kind:
		fields = itemOf(d, item)
	}
	if fields == nil {
		return nil, true, ErrWrongTarget
	}

	if !s.reads[method] {
		return wrote(method, rest(params, 1), fields), true, nil
	}

	return s.answerOf(method, key, fields), true, nil
}

// wrote is what a command that changes something answers: 0, as rTorrent does. A .set keeps its value where the command it sets reads it, so
// d.custom.set key,value is read back by d.custom=key; any other is noted in Calls and changes nothing, so a test that needs more handles it.
func wrote(method string, args []any, fields map[string]any) any {
	if base, isSet := strings.CutSuffix(method, ".set"); isSet && len(args) > 0 {
		key := base
		if len(args) > 1 {
			key += "=" + text(args[:len(args)-1])
		}
		fields[key] = args[len(args)-1]
	}

	return int64(0)
}

// multicall answers d.multicall2: a row for each download in the view, of what each command answers.
func (s *Server) multicall(params []any) (any, error) {
	view := str(at(params, 1))
	known := view == "" || view == "main"
	var in []Download
	for _, d := range s.downloads {
		if view == "" || view == "main" || slices.Contains(d.Views, view) {
			in = append(in, d)
		}
		known = known || slices.Contains(d.Views, view)
	}
	if !known && !slices.Contains(s.views, view) {
		return nil, &Fault{Code: -500, Message: "Could not find view."}
	}

	fields := make([]map[string]any, len(in))
	for i, d := range in {
		fields[i] = d.Fields
	}

	// a download's files, trackers or peers asked within d.multicall2 answer as their own multicall would, each command a word after the pattern
	inner := func(i int, method, args string) (any, error) {
		words := strings.Split(args, ",")
		commands := make([]any, 0, len(words))
		for _, w := range words[1:] {
			commands = append(commands, w)
		}
		items := map[string][]map[string]any{"f": in[i].Files, "t": in[i].Trackers, "p": in[i].Peers}[method[:1]]

		return s.rows(method, items, commands)
	}

	return s.rowsWith("d.multicall2", fields, rest(params, 2), inner)
}

// rows is a row for each item of what each command answers on it. A command is written as a multicall writes one: its name, =, and what it is
// given.
func (s *Server) rows(method string, items []map[string]any, commands []any) (any, error) {
	return s.rowsWith(method, items, commands, nil)
}

// rowsWith is rows, with the multicalls of each item's own files, trackers or peers answered by inner.
func (s *Server) rowsWith(method string, items []map[string]any, commands []any, inner func(i int, method, args string) (any, error)) (any, error) {
	keys := make([]string, len(commands))
	for i, c := range commands {
		cmd := str(c)
		name, args, ok := strings.Cut(cmd, "=")
		if !ok {
			return nil, &Fault{Code: -500, Message: "Could not find '=' in command '" + cmd + "'."}
		}
		if s.gone[name] {
			return nil, NoSuchCommand(name)
		}
		keys[i] = name
		if args != "" {
			keys[i] = cmd
		}
	}

	out := make([]any, 0, len(items))
	for n, item := range items {
		row := make([]any, len(keys))
		for i, k := range keys {
			name, args, _ := strings.Cut(k, "=")
			if inner != nil && slices.Contains([]string{"f.multicall", "t.multicall", "p.multicall"}, name) {
				v, err := inner(n, name, args)
				if err != nil {
					return nil, err
				}
				row[i] = v

				continue
			}
			row[i] = s.answerOf(method+": "+name, k, item)
		}
		out = append(out, row)
	}

	return out, nil
}

// answerOf is what an item's command answers, failing the test where the test gave it no answer.
func (s *Server) answerOf(method, key string, fields map[string]any) any {
	v, ok := fields[key]
	if !ok {
		s.t.Errorf("rtorrenttest: %s was asked of a made-up download, file, tracker or peer that has no answer for %s", method, key)
	}

	return v
}

// download is the download of a hash, or rTorrent's refusal of one it does not hold.
func (s *Server) download(target any) (Download, error) {
	hash := str(target)
	for _, d := range s.downloads {
		if strings.EqualFold(d.Hash, hash) {
			return d, nil
		}
	}

	return Download{}, ErrNotFound
}

// itemOf is the file, tracker or peer a target names after the download's hash: f0, t1, or p and the peer's id.
func itemOf(d Download, item string) map[string]any {
	if item[0] == 'p' {
		for _, p := range d.Peers {
			if p["p.id"] == item[1:] {
				return p
			}
		}

		return nil
	}
	n, err := strconv.Atoi(item[1:])
	list := d.Files
	if item[0] == 't' {
		list = d.Trackers
	}
	if err != nil || n < 0 || n >= len(list) {
		return nil
	}

	return list[n]
}

// Views has the stand-in know views that hold no download, as view.add makes one.
func (s *Server) Views(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.views = append(s.views, names...)
}

// str is a value that is text, or "" for one that is not.
func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}

	return ""
}

// at is the nth of a list, or nil.
func at(list []any, n int) any {
	if n < len(list) {
		return list[n]
	}

	return nil
}

// rest is a list after its first n.
func rest(list []any, n int) []any {
	if n < len(list) {
		return list[n:]
	}

	return nil
}

// text is what a command was given, as a multicall names it: each argument, joined by commas.
func text(args []any) string {
	parts := make([]string, len(args))
	for i, a := range args {
		switch a := a.(type) {
		case string:
			parts[i] = a
		case int64:
			parts[i] = strconv.FormatInt(a, 10)
		}
	}

	return strings.Join(parts, ",")
}
