package rtorrentrpc

// values.go writes a call as XML-RPC: a command and its arguments, as numbers, text, lists, records and bytes. answer.go reads what rTorrent
// sends back.

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Arguments are a command's arguments after its first, each sent as one of its own: what d.multicall2 and load.start take. A list of any other
// type is sent as one argument that is a list.
type Arguments = []any

// Raw is bytes sent as they are, as XML-RPC's base64: the .torrent file load.raw_start takes.
type Raw []byte

// request is a call as XML-RPC writes it: the method and every argument in order, a list of arguments spread among them.
func request(method string, params []any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><methodCall><methodName>`)
	_ = xml.EscapeText(&b, []byte(method)) // a buffer takes every write
	b.WriteString(`</methodName><params>`)
	for _, p := range spread(params) {
		b.WriteString(`<param>`)
		if err := writeValue(&b, reflect.ValueOf(p), 0); err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		b.WriteString(`</param>`)
	}
	b.WriteString(`</params></methodCall>`)

	return b.Bytes(), nil
}

// spread is the arguments with each list of Arguments in them laid out in its place.
func spread(params []any) []any {
	out := make([]any, 0, len(params))
	for _, p := range params {
		if list, ok := p.([]any); ok {
			out = append(out, list...)

			continue
		}
		out = append(out, p)
	}

	return out
}

// maxDepth is how deep a value may nest, which no command's argument comes near.
const maxDepth = 32

// writeValue writes one value: text, a number, true or false, bytes, a list or a record.
func writeValue(b *bytes.Buffer, v reflect.Value, depth int) error {
	if depth > maxDepth {
		return errors.New("a value nests too deep to send")
	}
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			// XML-RPC has no null; rTorrent reads an empty text where an argument is left out
			b.WriteString(`<value><string></string></value>`)

			return nil
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		b.WriteString(`<value><string></string></value>`)

		return nil
	}

	if raw, ok := reflect.TypeAssert[Raw](v); ok {
		b.WriteString(`<value><base64>` + base64.StdEncoding.EncodeToString(raw) + `</base64></value>`)

		return nil
	}

	// a kind not listed is one no command takes, and is refused below
	switch v.Kind() {
	case reflect.String:
		b.WriteString(`<value><string>`)
		_ = xml.EscapeText(b, []byte(v.String())) // a buffer takes every write
		b.WriteString(`</string></value>`)
	case reflect.Bool:
		if v.Bool() {
			b.WriteString(`<value><boolean>1</boolean></value>`)
		} else {
			b.WriteString(`<value><boolean>0</boolean></value>`)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.WriteString(`<value><i8>` + strconv.FormatInt(v.Int(), 10) + `</i8></value>`)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.Uint() > math.MaxInt64 {
			return fmt.Errorf("%d is larger than rTorrent's numbers hold", v.Uint())
		}
		b.WriteString(`<value><i8>` + strconv.FormatUint(v.Uint(), 10) + `</i8></value>`)
	case reflect.Float32, reflect.Float64:
		// rTorrent reads no fractions, and a number from JSON is a float however whole it is
		f := v.Float()
		if f != math.Trunc(f) || f >= 1<<63 || f < -(1<<63) {
			return fmt.Errorf("%v is not a whole number, and rTorrent takes no other", f)
		}
		b.WriteString(`<value><i8>` + strconv.FormatInt(int64(f), 10) + `</i8></value>`)
	case reflect.Slice, reflect.Array:
		b.WriteString(`<value><array><data>`)
		for i := range v.Len() {
			if err := writeValue(b, v.Index(i), depth+1); err != nil {
				return err
			}
		}
		b.WriteString(`</data></array></value>`)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("a record's names must be text, not %s", v.Type().Key())
		}
		b.WriteString(`<value><struct>`)
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, k := range keys {
			b.WriteString(`<member><name>`)
			_ = xml.EscapeText(b, []byte(k.String())) // a buffer takes every write
			b.WriteString(`</name>`)
			if err := writeValue(b, v.MapIndex(k), depth+1); err != nil {
				return err
			}
			b.WriteString(`</member>`)
		}
		b.WriteString(`</struct></value>`)
	default:
		return fmt.Errorf("a %s cannot be sent to rTorrent", v.Type())
	}

	return nil
}
