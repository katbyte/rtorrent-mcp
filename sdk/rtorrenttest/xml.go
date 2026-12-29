package rtorrenttest

// xml.go reads a call as rTorrent's XML-RPC reads one, and writes an answer as it writes one: every number as <i8>, true and false among
// them, since rTorrent has no other kind of number, and nothing as 0.

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// xmlValue is a <value> as encoding/xml reads one: the one typed element inside it.
type xmlValue struct {
	Inner []byte `xml:",innerxml"`
}

type xmlCall struct {
	XMLName xml.Name   `xml:"methodCall"`
	Method  string     `xml:"methodName"`
	Params  []xmlValue `xml:"params>param>value"`
}

// readCall reads a call: its command and what it was sent.
func readCall(body []byte) (method string, params []any, err error) {
	var c xmlCall
	if err := xml.Unmarshal(body, &c); err != nil {
		return "", nil, fmt.Errorf("the call does not read as XML-RPC: %w", err)
	}
	if c.Method == "" {
		return "", nil, errors.New("the call names no method")
	}

	params = make([]any, 0, len(c.Params))
	for _, p := range c.Params {
		v, err := readValue(p.Inner)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", c.Method, err)
		}
		params = append(params, v)
	}

	return c.Method, params, nil
}

// readValue reads what is inside a <value>. As rTorrent's reader, it takes no <double> and no value without a type.
func readValue(inner []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(inner))
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, errors.New("empty value element")
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}

		switch start.Name.Local {
		case "string":
			var s string
			err := d.DecodeElement(&s, &start)

			return s, err
		case "i4", "i8", "int":
			var s string
			if err := d.DecodeElement(&s, &start); err != nil {
				return nil, err
			}

			return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		case "boolean":
			var s string
			if err := d.DecodeElement(&s, &start); err != nil {
				return nil, err
			}
			switch s {
			case "1":
				return int64(1), nil
			case "0":
				return int64(0), nil
			}

			return nil, errors.New("unknown boolean value: " + s)
		case "base64":
			var s string
			if err := d.DecodeElement(&s, &start); err != nil {
				return nil, err
			}

			return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		case "array":
			var a struct {
				Values []xmlValue `xml:"data>value"`
			}
			if err := d.DecodeElement(&a, &start); err != nil {
				return nil, err
			}
			out := make([]any, 0, len(a.Values))
			for _, v := range a.Values {
				got, err := readValue(v.Inner)
				if err != nil {
					return nil, err
				}
				out = append(out, got)
			}

			return out, nil
		case "struct":
			var st struct {
				Members []struct {
					Name  string   `xml:"name"`
					Value xmlValue `xml:"value"`
				} `xml:"member"`
			}
			if err := d.DecodeElement(&st, &start); err != nil {
				return nil, err
			}
			out := map[string]any{}
			for _, m := range st.Members {
				got, err := readValue(m.Value.Inner)
				if err != nil {
					return nil, err
				}
				out[m.Name] = got
			}

			return out, nil
		default:
			return nil, errors.New("received unsupported value type: " + start.Name.Local)
		}
	}
}

// writeValue writes a value as rTorrent's XML-RPC does.
func writeValue(b *bytes.Buffer, v any) {
	switch v := v.(type) {
	case nil:
		b.WriteString(`<value><i8>0</i8></value>`)
	case string:
		b.WriteString(`<value><string>`)
		_ = xml.EscapeText(b, []byte(v))
		b.WriteString(`</string></value>`)
	case []byte:
		b.WriteString(`<value><base64>` + base64.StdEncoding.EncodeToString(v) + `</base64></value>`)
	case bool:
		if v {
			b.WriteString(`<value><i8>1</i8></value>`)
		} else {
			b.WriteString(`<value><i8>0</i8></value>`)
		}
	case map[string]any:
		b.WriteString(`<value><struct>`)
		for _, k := range slices.Sorted(maps.Keys(v)) {
			b.WriteString(`<member><name>`)
			_ = xml.EscapeText(b, []byte(k))
			b.WriteString(`</name>`)
			writeValue(b, v[k])
			b.WriteString(`</member>`)
		}
		b.WriteString(`</struct></value>`)
	default:
		rv := reflect.ValueOf(v)
		// a kind not listed is no value rTorrent answers
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			b.WriteString(`<value><i8>` + strconv.FormatInt(rv.Int(), 10) + `</i8></value>`)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			b.WriteString(`<value><i8>` + strconv.FormatUint(rv.Uint(), 10) + `</i8></value>`)
		case reflect.Slice, reflect.Array:
			b.WriteString(`<value><array><data>`)
			for i := range rv.Len() {
				writeValue(b, rv.Index(i).Interface())
			}
			b.WriteString(`</data></array></value>`)
		default:
			panic(fmt.Sprintf("rtorrenttest: rTorrent answers no %T", v))
		}
	}
}
