package rtorrentrpc

// scanner.go reads the small part of XML that XML-RPC is written in: elements with nothing in their opening but a name, text, and the five
// named characters and numbered ones. Reading only that part is several times quicker and lighter than reading all of XML, and it reads an
// answer as it arrives rather than once it is held whole.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

// syntaxError is an answer that is not XML as XML-RPC writes it.
type syntaxError struct{ msg string }

func (e *syntaxError) Error() string { return "XML syntax error: " + e.msg }

// broken says why an answer stopped reading: it is no XML at all where it is wrong, and was cut off where it ended early or the connection
// went.
func broken(err error, where string) error {
	if _, wrong := errors.AsType[*syntaxError](err); wrong {
		return fmt.Errorf("the answer is not XML-RPC: %w", err)
	}

	return fmt.Errorf("the answer is cut off %s: %w", where, err)
}

// cutOff is an end that comes part way through something.
func cutOff(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err
}

// kind is what the scanner read: an element's opening or its closing.
type kind int

const (
	opening kind = iota + 1
	closing
)

// scanner reads an answer a piece at a time, and writes the values in it as JSON.
type scanner struct {
	r *bufio.Reader
	// open are the elements opened and not yet closed, innermost last
	open []string
	// emptyOpen is an element written as <name/>, whose closing is the next piece read
	emptyOpen bool
	// text is the text read since it was last emptied, its characters written out
	text []byte

	// out is the JSON written so far; unsupported the first value JSON has no word for since it was last emptied
	out         []byte
	unsupported error
}

// newScanner is a scanner of the answer r.
func newScanner(r io.Reader) *scanner {
	return &scanner{r: bufio.NewReaderSize(r, 32<<10), open: make([]string, 0, 16)}
}

// next reads to the next opening or closing, keeping the text before it in s.text only when keep is set. At the end of the answer it is io.EOF, or
// io.ErrUnexpectedEOF while an element is still open.
func (s *scanner) next(keep bool) (k kind, name string, err error) {
	if s.emptyOpen {
		s.emptyOpen = false

		return closing, s.pop(), nil
	}

	for {
		b, err := s.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && len(s.open) > 0 {
				return 0, "", io.ErrUnexpectedEOF
			}

			return 0, "", err
		}
		if b != '<' {
			_ = s.r.UnreadByte()
			if err := s.readText(keep); err != nil {
				return 0, "", err
			}

			continue
		}

		b, err = s.r.ReadByte()
		if err != nil {
			return 0, "", cutOff(err)
		}
		switch b {
		case '/':
			name, err := s.readName()
			if err != nil {
				return 0, "", err
			}
			empty, err := s.skipToClose()
			if err != nil {
				return 0, "", err
			}
			if empty {
				return 0, "", &syntaxError{"a closing that closes itself: </" + name + "/>"}
			}
			if len(s.open) == 0 || s.open[len(s.open)-1] != name {
				return 0, "", s.wrongClose(name)
			}

			return closing, s.pop(), nil
		case '?':
			// <?xml version="1.0"?>, or any other instruction to a reader, says nothing of the answer
			if err := s.skipPast("?>"); err != nil {
				return 0, "", err
			}
		case '!':
			if err := s.readMarkup(keep); err != nil {
				return 0, "", err
			}
		default:
			_ = s.r.UnreadByte()
			name, err := s.readName()
			if err != nil {
				return 0, "", err
			}
			empty, err := s.skipToClose()
			if err != nil {
				return 0, "", err
			}
			s.open = append(s.open, name)
			s.emptyOpen = empty

			return opening, name, nil
		}
	}
}

// pop closes the innermost element open, and is its name.
func (s *scanner) pop() string {
	name := s.open[len(s.open)-1]
	s.open = s.open[:len(s.open)-1]

	return name
}

// wrongClose is a closing that does not close the innermost element open.
func (s *scanner) wrongClose(name string) error {
	if len(s.open) == 0 {
		return &syntaxError{"</" + name + "> closes nothing"}
	}

	return &syntaxError{"<" + s.open[len(s.open)-1] + "> closed by </" + name + ">"}
}

// readName reads an element's name, past any prefix before a colon, as XML-RPC's names have none that matters. A name of XML-RPC's is given as
// written in xmlrpcNames, so reading one takes no memory.
func (s *scanner) readName() (string, error) {
	var name [64]byte
	n := 0
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			return "", cutOff(err)
		}
		if b == '>' || b == '/' || b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			_ = s.r.UnreadByte()

			break
		}
		switch {
		case !nameByte(b):
			return "", &syntaxError{fmt.Sprintf("%q in an element's name", b)}
		case b == ':':
			n = 0
		case n == len(name):
			return "", &syntaxError{"an element's name longer than any of XML-RPC's: " + string(name[:])}
		default:
			name[n] = b
			n++
		}
	}
	if n == 0 {
		return "", &syntaxError{"an element with no name"}
	}

	if known, ok := xmlrpcNames[string(name[:n])]; ok {
		return known, nil
	}

	return string(name[:n]), nil
}

// xmlrpcNames are the names of the elements XML-RPC answers are written in.
var xmlrpcNames = func() map[string]string {
	out := map[string]string{}
	for _, name := range []string{"methodResponse", "params", "param", "value", "fault", "string", "i4", "i8", "int", "boolean", "double", "base64", "array", "data", "struct", "member", "name", "nil"} {
		out[name] = name
	}

	return out
}()

// nameByte is whether a byte may be in an element's name: letters, digits, and - _ . : as XML has them, and any byte of a letter outside ASCII.
func nameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_' || b == '.' || b == ':' || b >= 0x80
}

// skipToClose reads past the rest of an element's opening or closing, any attributes in it unread, and says whether it was <name/>.
func (s *scanner) skipToClose() (empty bool, err error) {
	var quote byte
	slash := false
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			return false, cutOff(err)
		}
		switch {
		case quote != 0:
			if b == quote {
				quote = 0
			}
		case b == '"' || b == '\'':
			quote = b
		case b == '>':
			return slash, nil
		case b == '<':
			return false, &syntaxError{"< inside an element's opening"}
		}
		slash = quote == 0 && b == '/'
	}
}

// skipPast reads past the next end, as "?>" or "-->", which is no longer than three bytes.
func (s *scanner) skipPast(end string) error {
	var last [3]byte
	seen := 0
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			return cutOff(err)
		}
		copy(last[:], last[1:])
		last[2] = b
		seen++
		if seen >= len(end) && string(last[3-len(end):]) == end {
			return nil
		}
	}
}

// readMarkup reads what follows <!: a comment, which says nothing, text marked CDATA, which is text as it is written, or a declaration of the
// document, which says nothing XML-RPC uses.
func (s *scanner) readMarkup(keep bool) error {
	head, err := s.r.Peek(2)
	if err != nil {
		return cutOff(err)
	}
	if string(head) == "--" {
		_, _ = s.r.Discard(2)

		return s.skipPast("-->")
	}

	if head, err := s.r.Peek(7); err == nil && string(head) == "[CDATA[" {
		_, _ = s.r.Discard(7)
		matched := 0
		for {
			b, err := s.r.ReadByte()
			if err != nil {
				return cutOff(err)
			}
			if keep {
				s.text = append(s.text, b)
			}
			switch {
			case b == ']' && matched < 2:
				matched++
			case b == '>' && matched == 2:
				if keep {
					s.text = s.text[:len(s.text)-3]
				}

				return nil
			case b != ']':
				matched = 0
			}
		}
	}

	return s.skipPast(">")
}

// readText reads text up to the next element, writing out the characters written by name or number and making each line end a line feed, as XML
// reads them. It is kept in s.text when keep is set; checked and let go when not.
func (s *scanner) readText(keep bool) error {
	for {
		buffered, err := s.r.Peek(max(1, s.r.Buffered()))
		if len(buffered) == 0 {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}

		i := bytes.IndexAny(buffered, "<&\r")
		if i < 0 {
			if keep {
				s.text = append(s.text, buffered...)
			}
			_, _ = s.r.Discard(len(buffered))

			continue
		}
		if keep {
			s.text = append(s.text, buffered[:i]...)
		}
		at := buffered[i]
		_, _ = s.r.Discard(i)
		switch at {
		case '<':
			return nil
		case '\r':
			_, _ = s.r.Discard(1)
			if next, err := s.r.Peek(1); err == nil && next[0] == '\n' {
				_, _ = s.r.Discard(1)
			}
			if keep {
				s.text = append(s.text, '\n')
			}
		case '&':
			_, _ = s.r.Discard(1)
			if err := s.readCharacter(keep); err != nil {
				return err
			}
		}
	}
}

// readCharacter reads a character written by its name or number, after its &, and keeps it when keep is set.
func (s *scanner) readCharacter(keep bool) error {
	var written [12]byte
	n := 0
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			return cutOff(err)
		}
		if b == ';' {
			break
		}
		if n == len(written) {
			return &syntaxError{"a character written by a name or number too long to be one: &" + string(written[:n])}
		}
		written[n] = b
		n++
	}

	var r rune
	switch name := written[:n]; string(name) {
	case "amp":
		r = '&'
	case "lt":
		r = '<'
	case "gt":
		r = '>'
	case "apos":
		r = '\''
	case "quot":
		r = '"'
	default:
		base, digits := 10, name
		if len(digits) > 0 && digits[0] == '#' {
			digits = digits[1:]
			if len(digits) > 0 && (digits[0] == 'x' || digits[0] == 'X') {
				base, digits = 16, digits[1:]
			}
			n, err := strconv.ParseUint(string(digits), base, 32)
			if err == nil && n > 0 && n <= utf8.MaxRune && utf8.ValidRune(rune(n)) {
				r = rune(n)

				break
			}
		}

		return &syntaxError{"invalid character entity &" + string(name) + ";"}
	}
	if keep {
		s.text = utf8.AppendRune(s.text, r)
	}

	return nil
}

// expect reads to the next element, which must be the one named.
func (s *scanner) expect(name string) error {
	got, err := s.nextStart()
	if err != nil {
		return err
	}
	if got != name {
		return fmt.Errorf("the answer holds <%s> where XML-RPC has <%s>", got, name)
	}

	return nil
}

// nextStart is the next element's opening, past any text between elements.
func (s *scanner) nextStart() (string, error) {
	k, name, err := s.next(false)
	switch {
	case errors.Is(err, io.EOF):
		return "", errors.New("the answer ends before it says anything")
	case err != nil:
		return "", broken(err, "where XML-RPC has more")
	case k == closing:
		return "", fmt.Errorf("the answer closes <%s> where XML-RPC has more", name)
	}

	return name, nil
}
