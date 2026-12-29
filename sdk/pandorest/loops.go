package main

// loops.go reads the commands rTorrent makes in a loop over a table of names: the colours of its screen, and the counters of each kind of
// socket libtorrent keeps. Each loop is written out once per name, its name filled in, and read as any other registration.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// loop is one loop that makes commands from a table. The reader knows each by its first line, so a loop that changes is an error to look at
// again rather than commands quietly lost.
type loop struct {
	file string
	head string
	// names are the table's names, by their index; from is the first the loop makes commands for
	names func(root, lib string) ([]string, error)
	from  int
	// uses are how the body writes a name, each replaced by the name as a literal; declares is the line the body names it in, which goes, and
	// prefix what that line puts before the table's name
	declares string
	prefix   string
	uses     []string
	// firstOnly is the block that is run for the first name alone, which then goes on to the next: the rest of the body is for the others
	firstOnly string
}

const (
	socketHead     = "for (uint32_t i = 0; i < torrent::runtime::SocketManager::category_count; ++i) {"
	socketDeclares = `auto category_name = "system.sockets." + torrent::option_to_str_or_throw(torrent::OPTION_SOCKET_CATEGORY, i);`
)

var loops = []loop{
	{
		file: "command_ui.cc", head: "for (int color_id = 1; color_id < display::RCOLOR_MAX; color_id++) {", from: 1,
		names: colours, uses: []string{"std::string(display::color_vars[color_id])", "display::color_vars[color_id]"},
	},
	{
		file: "command_system.cc", head: socketHead, names: socketCategories, declares: socketDeclares, prefix: "system.sockets.", uses: []string{"category_name"},
		firstOnly: "if (i == 0) {",
	},
}

// unroll writes out every loop in a file's text, each name's body in place of the loop and every other line blanked, so that each comes out
// at the lines it is written on. The text comes back with its loops blanked.
func unroll(file, text, root, lib string) (rest string, bodies []string, err error) {
	for _, l := range loops {
		if l.file != file {
			continue
		}
		names, err := l.names(root, lib)
		if err != nil {
			return "", nil, err
		}

		found := 0
		for {
			at := strings.Index(text, l.head)
			if at < 0 {
				break
			}
			found++
			_, end, ok := splitArgs(text, at+len(l.head)-1)
			if !ok {
				return "", nil, fmt.Errorf("%s:%d: the loop is never closed", file, lineOf(text, at))
			}
			body := text[at+len(l.head) : end]
			for i := l.from; i < len(names); i++ {
				one, err := l.once(body, names[i], i == l.from)
				if err != nil {
					return "", nil, fmt.Errorf("%s:%d: %w", file, lineOf(text, at), err)
				}
				bodies = append(bodies, blank(text[:at+len(l.head)])+one+blank(text[end:]))
			}
			text = text[:at] + blank(text[at:end+1]) + text[end+1:]
		}
		if found == 0 {
			return "", nil, fmt.Errorf("%s: no loop starts %q, which the reader knows: look at how the file makes these commands now", file, l.head)
		}
	}

	return text, bodies, nil
}

// once is the loop's body for one name, as long as the body is, line for line.
func (l loop) once(body, name string, first bool) (string, error) {
	if l.declares != "" {
		at := strings.Index(body, l.declares)
		if at < 0 {
			return "", fmt.Errorf("the loop no longer names its name with %q", l.declares)
		}
		body = body[:at] + blank(l.declares) + body[at+len(l.declares):]
	}
	if l.firstOnly != "" {
		at := strings.Index(body, l.firstOnly)
		if at < 0 {
			return "", fmt.Errorf("the loop no longer has %q", l.firstOnly)
		}
		_, end, ok := splitArgs(body, at+len(l.firstOnly)-1)
		if !ok || !strings.HasSuffix(strings.TrimSpace(body[at+len(l.firstOnly):end]), "continue;") {
			return "", fmt.Errorf("%q no longer ends in continue", l.firstOnly)
		}
		if first {
			body = body[:end] + blank(body[end:])
		} else {
			body = body[:at] + blank(body[at:end+1]) + body[end+1:]
		}
	}

	for _, use := range l.uses {
		body = replaceWord(body, use, `"`+l.prefix+name+`"`)
	}

	return body, nil
}

// replaceWord replaces each use of an expression that is not part of a longer name.
func replaceWord(text, use, with string) string {
	var out strings.Builder
	for {
		at := strings.Index(text, use)
		if at < 0 {
			out.WriteString(text)

			return out.String()
		}
		end := at + len(use)
		whole := (at == 0 || !isIdent(text[at-1])) && (end == len(text) || !isIdent(text[end]))
		out.WriteString(text[:at])
		if whole {
			out.WriteString(with)
		} else {
			out.WriteString(use)
		}
		text = text[end:]
	}
}

// blank is text with every character but its line breaks turned to spaces.
func blank(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}

		return ' '
	}, s)
}

// quoted finds the string literals in a C++ initialiser, and nullptr or NULL where one stands for none.
var quoted = regexp.MustCompile(`"([^"\\]*)"|\bnullptr\b|\bNULL\b`)

// table is the names in the initialiser that follows start in the file at path, in order, "" for nullptr. A trailing NULL, which ends a
// table libtorrent walks, is not one of them.
func table(path, start string) ([]string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // a file of the checkout named on the command line
	if err != nil {
		return nil, err
	}
	text := stripComments(string(data))
	at := strings.Index(text, start)
	if at < 0 {
		return nil, fmt.Errorf("%s: no %q, where the reader looks for the names", path, start)
	}
	end := strings.Index(text[at:], "};")
	if end < 0 {
		return nil, fmt.Errorf("%s: %q is never closed", path, start)
	}

	var names []string
	for _, m := range quoted.FindAllStringSubmatch(text[at+len(start):at+end], -1) {
		names = append(names, m[1])
	}
	if n := len(names); n > 0 && names[n-1] == "" && strings.Contains(text[at:at+end], "NULL") {
		names = names[:n-1]
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: %q holds no names", path, start)
	}

	return names, nil
}

// colours are the commands for the colours of rTorrent's screen, by colour; the first is ncurses' own, which has none.
func colours(root, _ string) ([]string, error) {
	return table(filepath.Join(root, "src", "display", "color_map.h"), "color_vars{")
}

// socketCategories are the kinds of socket libtorrent counts, by their index, as its table of option names has them. The count the loop
// runs to is checked against the table, so a kind added to one and not the other is an error.
func socketCategories(_, lib string) ([]string, error) {
	if lib == "" {
		return nil, errors.New("rTorrent names its socket counters after libtorrent's kinds of socket: name a checkout of libtorrent too")
	}
	names, err := table(filepath.Join(lib, "src", "torrent", "utils", "option_strings.cc"), "option_list_socket_category[] = {")
	if err != nil {
		return nil, err
	}

	header := filepath.Join(lib, "src", "torrent", "runtime", "socket_manager.h")
	data, err := os.ReadFile(header) //nolint:gosec // a file of the checkout named on the command line
	if err != nil {
		return nil, err
	}
	m := regexp.MustCompile(`category_count\s*=\s*(\d+)`).FindSubmatch(data)
	if m == nil {
		return nil, fmt.Errorf("%s: no category_count, which the loop runs to", header)
	}
	if string(m[1]) != strconv.Itoa(len(names)) {
		return nil, fmt.Errorf("libtorrent counts %s kinds of socket and names %d", m[1], len(names))
	}

	return names, nil
}
