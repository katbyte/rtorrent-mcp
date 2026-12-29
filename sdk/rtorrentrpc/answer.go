package rtorrentrpc

// answer.go reads rTorrent's answer as the JSON of the values in it, as it arrives: a list of thousands of downloads is never held as XML, nor
// as values to be made JSON later, and the generated client decodes it as it would any answer.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf8"
)

// Fault is a call rTorrent refused, as XML-RPC carries it: a code and rTorrent's words.
type Fault struct { //nolint:errname // XML-RPC's own name for a refusal
	Code    int
	Message string
}

func (f *Fault) Error() string { return fmt.Sprintf("%s (fault %d)", f.Message, f.Code) }

// answer reads rTorrent's answer to one call: the JSON of the value it sent, or the fault it refused the call with. A value JSON has no word for,
// as a fraction that is no number, is an error.
func answer(r io.Reader) ([]byte, error) {
	s := newScanner(r)
	if err := s.response(); err != nil {
		return nil, err
	}

	return s.value()
}

// response reads to the value rTorrent answered with, whose <value> is then open. A refusal is the Fault it carries.
func (s *scanner) response() error {
	if err := s.expect("methodResponse"); err != nil {
		return err
	}
	name, err := s.nextStart()
	if err != nil {
		return err
	}

	switch name {
	case "params":
		if err := s.expect("param"); err != nil {
			return err
		}

		return s.expect("value")
	case "fault":
		if err := s.expect("value"); err != nil {
			return err
		}
		s.out = s.out[:0]
		if err := s.readValue(0); err != nil {
			return err
		}

		return faultOf(s.out)
	default:
		return fmt.Errorf("the answer holds <%s> where XML-RPC has its params or a fault", name)
	}
}

// value reads the value whose <value> is open, as JSON.
func (s *scanner) value() ([]byte, error) {
	s.out, s.unsupported = s.out[:0], nil
	if err := s.readValue(0); err != nil {
		return nil, err
	}
	if s.unsupported != nil {
		return nil, s.unsupported
	}

	return s.out, nil
}

// item is where one value of a list lies in a scanner's JSON, and the first thing in it JSON has no word for.
type item struct {
	start, end  int
	unsupported error
}

// items reads the list whose <value> is open, each value in it written as JSON one after another, and is where each lies. A value that is not a
// list is written whole, and notList is the kind of value it is instead.
func (s *scanner) items() (items []item, notList string, err error) {
	s.out = s.out[:0]
	name, err := s.valueType()
	if err != nil {
		return nil, "", err
	}
	if name != "array" {
		if err := s.writeValue(name, 0); err != nil {
			return nil, "", err
		}

		return nil, kindOf(s.out), nil
	}

	if err := s.expect("data"); err != nil {
		return nil, "", err
	}
	for {
		more, err := s.nextItem()
		if err != nil {
			return nil, "", err
		}
		if !more {
			return items, "", s.closeValue()
		}

		s.unsupported = nil
		start := len(s.out)
		if err := s.readValue(1); err != nil {
			return nil, "", err
		}
		items = append(items, item{start: start, end: len(s.out), unsupported: s.unsupported})
	}
}

// kindOf is the kind of value some JSON that is not a list is, in words.
func kindOf(data []byte) string {
	switch data[0] {
	case '"':
		return "text"
	case '{':
		return "a record"
	case 't', 'f':
		return "true or false"
	case 'n':
		return "nothing"
	default:
		return "a number"
	}
}

// faultOf is the fault the JSON of a record of faultCode and faultString makes.
func faultOf(data []byte) error {
	var m map[string]any
	if data[0] != '{' || json.Unmarshal(data, &m) != nil {
		return errors.New("the answer's fault is not a record of its code and words")
	}

	return faultIn(m)
}

// faultIn is the fault a record of faultCode and faultString makes.
func faultIn(m map[string]any) *Fault {
	f := &Fault{}
	if code, ok := m["faultCode"].(float64); ok {
		f.Code = int(code)
	}
	if text, ok := m["faultString"].(string); ok {
		f.Message = text
	}

	return f
}

// readValue reads a value whose <value> is open, through its </value>, writing it as JSON. A value with no type inside it is text, as XML-RPC says.
func (s *scanner) readValue(depth int) error {
	if depth > maxDepth {
		return errors.New("the answer nests deeper than any of rTorrent's")
	}

	// the room for the JSON doubles when it runs short: append adds only a quarter to a long one, copying a long answer many times over
	if room := cap(s.out) - len(s.out); room < 4<<10 {
		s.out = slices.Grow(s.out, max(cap(s.out), 4<<10))
	}

	name, err := s.valueType()
	if err != nil {
		return err
	}

	return s.writeValue(name, depth)
}

// valueType reads to the type inside a <value> that is open, and is its name. It is "" for a value with no type, whose text is then in s.text
// and whose </value> has been read.
func (s *scanner) valueType() (string, error) {
	s.text = s.text[:0]
	k, name, err := s.next(true)
	switch {
	case err != nil:
		return "", broken(err, "inside a value")
	case k == closing:
		return "", nil
	}

	return name, nil
}

// writeValue writes, as JSON, the value whose type valueType read, through its </value>.
func (s *scanner) writeValue(name string, depth int) error {
	if name == "" {
		s.out = appendText(s.out, s.text)

		return nil
	}

	if err := s.readTyped(name, depth); err != nil {
		return err
	}

	return s.closeValue()
}

// closeValue reads past the </value> after a typed value.
func (s *scanner) closeValue() error {
	k, name, err := s.next(false)
	switch {
	case err != nil:
		return broken(err, "inside a value")
	case k == opening:
		return fmt.Errorf("a value holds <%s> after its own type", name)
	}

	return nil
}

// readTyped reads the typed element inside a value, through its closing, writing it as JSON.
func (s *scanner) readTyped(name string, depth int) error {
	switch name {
	case "array":
		return s.readArray(depth)
	case "struct":
		return s.readStruct(depth)
	case "nil":
		if err := s.skip(); err != nil {
			return err
		}
		s.out = append(s.out, "null"...)

		return nil
	case "string", "i4", "i8", "int", "boolean", "double", "base64":
	default:
		return fmt.Errorf("the answer holds a <%s>, which XML-RPC has no such value as", name)
	}

	if err := s.elementText(); err != nil {
		return err
	}
	switch name {
	case "string":
		s.out = appendText(s.out, s.text)
	case "boolean":
		switch string(bytes.TrimSpace(s.text)) {
		case "1":
			s.out = append(s.out, "true"...)
		case "0":
			s.out = append(s.out, "false"...)
		default:
			return fmt.Errorf("the answer holds %q as true or false", s.text)
		}
	case "double":
		f, err := strconv.ParseFloat(string(bytes.TrimSpace(s.text)), 64)
		if err != nil {
			return fmt.Errorf("the answer holds %q as a number", s.text)
		}
		s.out = s.appendFraction(s.out, f)
	case "base64":
		written := bytes.Join(bytes.Fields(s.text), nil)
		raw := make([]byte, base64.StdEncoding.DecodedLen(len(written)))
		n, err := base64.StdEncoding.Decode(raw, written)
		if err != nil {
			return fmt.Errorf("the answer holds bytes that do not read: %w", err)
		}
		s.out = appendText(s.out, raw[:n])
	default:
		n, ok := wholeNumber(s.text)
		if !ok {
			return fmt.Errorf("the answer holds %q as a number", s.text)
		}
		s.out = strconv.AppendInt(s.out, n, 10)
	}

	return nil
}

// appendFraction is a fraction as JSON writes it. One JSON has no word for, as NaN, is written as null and kept as the first unsupported.
func (s *scanner) appendFraction(out []byte, f float64) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		if s.unsupported == nil {
			s.unsupported = &json.UnsupportedValueError{Value: reflect.ValueOf(f), Str: strconv.FormatFloat(f, 'g', -1, 64)}
		}

		return append(out, "null"...)
	}

	format := byte('f')
	if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}

	return strconv.AppendFloat(out, f, format, -1, 64)
}

// appendText is text as JSON writes it, quoted and escaped, with bytes that are not UTF-8 written as the character that stands in for them.
func appendText(out, text []byte) []byte {
	const hex = "0123456789abcdef"

	out = append(out, '"')
	start := 0
	for i := 0; i < len(text); {
		b := text[i]
		if b >= 0x20 && b < utf8.RuneSelf && b != '"' && b != '\\' {
			i++

			continue
		}
		if b >= utf8.RuneSelf {
			r, size := utf8.DecodeRune(text[i:])
			if r != utf8.RuneError || size != 1 {
				i += size

				continue
			}
		}

		out = append(out, text[start:i]...)
		switch b {
		case '"', '\\':
			out = append(out, '\\', b)
		case '\n':
			out = append(out, `\n`...)
		case '\r':
			out = append(out, `\r`...)
		case '\t':
			out = append(out, `\t`...)
		default:
			if b >= utf8.RuneSelf {
				out = append(out, `�`...)
			} else {
				out = append(out, '\\', 'u', '0', '0', hex[b>>4], hex[b&0xF])
			}
		}
		i++
		start = i
	}
	out = append(out, text[start:]...)

	return append(out, '"')
}

// wholeNumber is the number text writes, with space either side of it.
func wholeNumber(written []byte) (int64, bool) {
	digits := bytes.TrimSpace(written)
	negative := len(digits) > 0 && digits[0] == '-'
	if len(digits) > 0 && (digits[0] == '-' || digits[0] == '+') {
		digits = digits[1:]
	}
	// eighteen digits never pass what an int64 holds, so a number that short is added up as it is read
	if len(digits) == 0 || len(digits) > 18 {
		n, err := strconv.ParseInt(string(bytes.TrimSpace(written)), 10, 64)

		return n, err == nil
	}

	var n int64
	for _, d := range digits {
		if d < '0' || d > '9' {
			return 0, false
		}
		n = n*10 + int64(d-'0')
	}
	if negative {
		n = -n
	}

	return n, true
}

// elementText reads the text of an element whose opening has been read, through its closing, into s.text.
func (s *scanner) elementText() error {
	s.text = s.text[:0]
	k, name, err := s.next(true)
	switch {
	case err != nil:
		return broken(err, "inside a value")
	case k == opening:
		return fmt.Errorf("a value's text holds <%s>", name)
	}

	return nil
}

// skip reads past the closing of the element whose opening was read last, and all inside it.
func (s *scanner) skip() error {
	inside := len(s.open) - 1
	for {
		k, _, err := s.next(false)
		if err != nil {
			return broken(err, "inside a value")
		}
		if k == closing && len(s.open) == inside {
			return nil
		}
	}
}

// readArray reads <array><data><value>...</value>...</data></array> from after <array>, writing it as a JSON list.
func (s *scanner) readArray(depth int) error {
	if err := s.expect("data"); err != nil {
		return err
	}

	s.out = append(s.out, '[')
	for i := 0; ; i++ {
		more, err := s.nextItem()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		if i > 0 {
			s.out = append(s.out, ',')
		}
		if err := s.readValue(depth + 1); err != nil {
			return err
		}
	}
	s.out = append(s.out, ']')

	return nil
}

// nextItem reads to a list's next value, whose <value> is then open. Past the list's last, it reads through </array> and is false.
func (s *scanner) nextItem() (bool, error) {
	k, name, err := s.next(false)
	switch {
	case err != nil:
		return false, broken(err, "inside a list")
	case k == closing:
		// </data>, then </array>
		return false, s.closeElement("array")
	case name != "value":
		return false, fmt.Errorf("a list holds <%s> where XML-RPC has a value", name)
	}

	return true, nil
}

// readStruct reads <struct><member><name>..</name><value>..</value></member>...</struct> from after <struct>, writing it as a JSON record.
func (s *scanner) readStruct(depth int) error {
	s.out = append(s.out, '{')
	for members := 0; ; members++ {
		k, name, err := s.next(false)
		switch {
		case err != nil:
			return broken(err, "inside a record")
		case k == closing:
			s.out = append(s.out, '}')

			return nil
		case name != "member":
			return fmt.Errorf("a record holds <%s> where XML-RPC has a member", name)
		}

		if err := s.expect("name"); err != nil {
			return err
		}
		if err := s.elementText(); err != nil {
			return err
		}
		if members > 0 {
			s.out = append(s.out, ',')
		}
		s.out = append(appendText(s.out, s.text), ':')

		if err := s.expect("value"); err != nil {
			return err
		}
		if err := s.readValue(depth + 1); err != nil {
			return err
		}
		if err := s.closeElement("member"); err != nil {
			return err
		}
	}
}

// closeElement reads past the closing of the element named, the innermost open, with nothing but text before it. The scanner holds every
// closing to the element open, so the next closing is this one's.
func (s *scanner) closeElement(name string) error {
	k, got, err := s.next(false)
	switch {
	case err != nil:
		return broken(err, "before </"+name+">")
	case k == opening:
		return fmt.Errorf("the answer holds <%s> where XML-RPC closes <%s>", got, name)
	}

	return nil
}
