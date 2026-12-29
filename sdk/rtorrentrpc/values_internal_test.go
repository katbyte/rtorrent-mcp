package rtorrentrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

// A call is written as XML-RPC writes one, with text escaped.
func TestACallIsWrittenAsXMLRPC(t *testing.T) {
	t.Parallel()

	got, err := request("d.custom1.set", []any{"0123", "a <b> & c"})
	if err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0"?><methodCall><methodName>d.custom1.set</methodName><params><param><value><string>0123</string></value></param><param><value><string>a &lt;b&gt; &amp; c</string></value></param></params></methodCall>`
	if string(got) != want {
		t.Errorf("wrote\n%s\nwant\n%s", got, want)
	}
}

// response is an answer of one value, as XML-RPC writes it.
func response(value string) []byte {
	return []byte(`<?xml version="1.0"?><methodResponse><params><param><value>` + value + `</value></param></params></methodResponse>`)
}

// Every value XML-RPC has is read as JSON writes it, as rTorrent and the web servers in front of it write them.
func TestEveryValueXMLRPCHasIsRead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ value, want string }{
		{`<string>alpha.bin</string>`, `"alpha.bin"`},
		{`<string/>`, `""`},
		{`untyped text`, `"untyped text"`},
		{`<i8>1048576</i8>`, `1048576`},
		{`<i4>-1</i4>`, `-1`},
		{`<int> 7 </int>`, `7`},
		{`<i8>+0012</i8>`, `12`},
		{`<i8>-9223372036854775808</i8>`, `-9223372036854775808`},
		{`<boolean>1</boolean>`, `true`},
		{`<boolean>0</boolean>`, `false`},
		{`<double>1.5</double>`, `1.5`},
		{`<double>1e-9</double>`, `1e-09`},
		{"<base64>ZDg6\nYW5u</base64>", `"d8:ann"`},
		{`<nil/>`, `null`},
		{`<array><data></data></array>`, `[]`},
		{`<array><data><value><i8>1</i8></value><value><array><data><value><string>x</string></value></data></array></value></data></array>`, `[1,["x"]]`},
		{`<struct><member><name>dht</name><value><string>off</string></value></member><member><name>active</name><value><i8>0</i8></value></member></struct>`, `{"dht":"off","active":0}`},
		{"<array>\n  <data>\n    <value><i8>1</i8></value>\n  </data>\n</array>", `[1]`},
		{`<string>a &amp; b &lt;c&gt; &quot;d&quot; &apos;e&apos; &#233;&#x263A;</string>`, `"a & b <c> \"d\" 'e' é☺"`},
		{"<string>tab\there\r\nline \\ end\x01</string>", `"tab\there\nline \\ end\u0001"`},
		{"<string>bad \xff byte</string>", `"bad \ufffd byte"`},
		{`<string><![CDATA[<kept> & as is]]></string>`, `"\u003ckept\u003e \u0026 as is"`},
		{`<!-- a note --><string>after a note</string>`, `"after a note"`},
		{`<string>a&#13;b</string>`, `"a\rb"`},
		{`<string xml:space="preserve">with an attribute</string>`, `"with an attribute"`},
		{`<ex:i8 xmlns:ex="http://ws.apache.org/xmlrpc/namespaces/extensions">5</ex:i8>`, `5`},
	} {
		got, err := answer(bytes.NewReader(response(tc.value)))
		if err != nil || !json.Valid(got) {
			t.Errorf("%s read as %s (%v), want %s", tc.value, got, err, tc.want)

			continue
		}
		var a, b any
		_ = json.Unmarshal(got, &a)
		_ = json.Unmarshal([]byte(tc.want), &b)
		if fmt.Sprintf("%#v", a) != fmt.Sprintf("%#v", b) {
			t.Errorf("%s read as %s, want %s", tc.value, got, tc.want)
		}
	}
}

// A refusal is read as the Fault it carries.
func TestARefusalIsReadAsItsFault(t *testing.T) {
	t.Parallel()

	body := `<?xml version="1.0"?><methodResponse><fault><value><struct><member><name>faultCode</name><value><i8>-506</i8></value></member><member><name>faultString</name><value><string>method 'x' not defined</string></value></member></struct></value></fault></methodResponse>`
	_, err := answer(strings.NewReader(body))
	if f, ok := errors.AsType[*Fault](err); !ok || f.Code != -506 || f.Message != "method 'x' not defined" || f.Error() != "method 'x' not defined (fault -506)" {
		t.Errorf("read %v, want fault -506 and its words", err)
	}

	if _, err := answer(strings.NewReader(`<methodResponse><fault><value><string>no</string></value></fault></methodResponse>`)); err == nil || !strings.Contains(err.Error(), "not a record") {
		t.Errorf("a fault that is not a record read as %v", err)
	}
}

// An answer that is not XML-RPC, or is cut off, is an error that says what is wrong with it.
func TestAnAnswerThatDoesNotReadSaysWhy(t *testing.T) {
	t.Parallel()

	deep := strings.Repeat(`<array><data><value>`, 40) + `<i8>1</i8>` + strings.Repeat(`</value></data></array>`, 40)
	for _, tc := range []struct {
		name, body, want string
	}{
		{"nothing", ``, ""},
		{"a web page", `<html><body>ruTorrent</body></html>`, "methodResponse"},
		{"no value", `<methodResponse><params></params></methodResponse>`, ""},
		{"cut off", `<methodResponse><params><param><value><string>alp`, "cut off"},
		{"an unknown kind", string(response(`<date>2026</date>`)), "no such value"},
		{"a number that is not one", string(response(`<i8>lots</i8>`)), "as a number"},
		{"a fraction that is not one", string(response(`<double>half</double>`)), "as a number"},
		{"true that is not", string(response(`<boolean>yes</boolean>`)), "true or false"},
		{"bytes that are not", string(response(`<base64>!!!</base64>`)), "bytes that do not read"},
		{"a list without its data", string(response(`<array><value/></array>`)), ""},
		{"a list holding something else", string(response(`<array><data><member/></data></array>`)), "where XML-RPC has a value"},
		{"a record holding something else", string(response(`<struct><value/></struct>`)), "where XML-RPC has a member"},
		{"text holding an element", string(response(`<string>a<b/></string>`)), "holds <b>"},
		{"a value holding two", string(response(`<string>a</string><string>b</string>`)), "after its own type"},
		{"nested too deep", string(response(deep)), "nests deeper"},
		{"not XML", `<methodResponse><params>&bogus;`, "not XML-RPC"},
		{"something else inside", `<methodResponse><result/></methodResponse>`, "where XML-RPC has its params or a fault"},
		{"params with no param", `<methodResponse><params><value/></params></methodResponse>`, "where XML-RPC has <param>"},
		{"a param with no value", `<methodResponse><params><param><string/></param></params></methodResponse>`, "where XML-RPC has <value>"},
		{"a fault with no value", `<methodResponse><fault><struct/></fault></methodResponse>`, "where XML-RPC has <value>"},
		{"a fault cut off", `<methodResponse><fault><value><struct>`, "cut off inside a record"},
		{"closed early", `<methodResponse></methodResponse>`, "closes <methodResponse>"},
		{"a value cut off after its type", `<methodResponse><params><param><value><string>a</string>`, "cut off inside a value"},
		{"a number cut off", `<methodResponse><params><param><value><i8>1`, "cut off"},
		{"a number holding an element", string(response(`<i8><b/></i8>`)), "holds <b>"},
		{"true cut off", `<methodResponse><params><param><value><boolean>1`, "cut off"},
		{"a fraction cut off", `<methodResponse><params><param><value><double>1`, "cut off"},
		{"bytes cut off", `<methodResponse><params><param><value><base64>ZA`, "cut off"},
		{"nothing cut off", `<methodResponse><params><param><value><nil>`, ""},
		{"a list cut off", `<methodResponse><params><param><value><array><data>`, "cut off inside a list"},
		{"a list's value that does not read", string(response(`<array><data><value><i8>x</i8></value></data></array>`)), "as a number"},
		{"a list not closed", string(response(`<array><data></data><value/></array>`)), "where XML-RPC closes <array>"},
		{"a list closed wrongly", `<methodResponse><params><param><value><array><data></data></struct>`, "not XML-RPC"},
		{"a list cut off at its end", `<methodResponse><params><param><value><array><data></data>`, "cut off before </array>"},
		{"a member with no name", string(response(`<struct><member><value/></member></struct>`)), "where XML-RPC has <name>"},
		{"a name holding an element", string(response(`<struct><member><name><b/></name></member></struct>`)), "holds <b>"},
		{"a member with no value", string(response(`<struct><member><name>a</name><string/></member></struct>`)), "where XML-RPC has <value>"},
		{"a member whose value does not read", string(response(`<struct><member><name>a</name><value><i8>x</i8></value></member></struct>`)), "as a number"},
		{"a member holding more", string(response(`<struct><member><name>a</name><value/><value/></member></struct>`)), "where XML-RPC closes <member>"},
		{"a closing that closes nothing", `</methodResponse>`, "closes nothing"},
		{"a closing that closes another", string(response(`<string>a</i8>`)), "<string> closed by </i8>"},
		{"a closing that closes itself", string(response(`<string>a</string/>`)), "closes itself"},
		{"an element with no name", string(response(`< >`)), "no name"},
		{"a closing with no name", string(response(`<string></>`)), "no name"},
		{"a name with a byte no name has", string(response(`<str!ng/>`)), "in an element's name"},
		{"a name too long", string(response(`<` + strings.Repeat("n", 70) + `/>`)), "longer than any"},
		{"an opening holding another", string(response(`<string <i8>`)), "< inside"},
		{"an opening cut off", `<methodResponse><params><param><value><string a="x`, "cut off"},
		{"a name cut off", `<methodResponse><params><param><value><str`, "cut off"},
		{"an element cut off at its <", `<methodResponse><params><param><value><`, "cut off"},
		{"a closing cut off", `<methodResponse><params><param><value><string>a</str`, "cut off"},
		{"a declaration cut off", `<?xml version="1.0"`, "cut off"},
		{"a note cut off", `<methodResponse><!-- a note`, "cut off"},
		{"markup cut off at its <!", `<methodResponse><!`, "cut off"},
		{"a declaration of the document cut off", `<!DOCTYPE methodResponse`, "cut off"},
		{"text marked as it is cut off", `<methodResponse><params><param><value><string><![CDATA[alp`, "cut off"},
		{"a character with no number", string(response(`<string>&#0;</string>`)), "invalid character"},
		{"a character past the last there is", string(response(`<string>&#x110000;</string>`)), "invalid character"},
		{"a character too long to be one", string(response(`<string>&abcdefghijklmnop;</string>`)), "too long"},
		{"a character cut off", `<methodResponse><params><param><value><string>&am`, "cut off"},
		{"a closing cut off after its name", `<methodResponse><params><param><value><string>a</string `, "cut off"},
		{"a connection that went", "", "cut off"},
	} {
		var r io.Reader = strings.NewReader(tc.body)
		if tc.name == "a connection that went" {
			r = io.MultiReader(strings.NewReader(`<methodResponse><params><param><value><string>alp`), failing{})
		}
		_, err := answer(r)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}
}

// A call is framed as SCGI frames one: its headers' length, the headers, a comma, then the call.
func TestACallIsFramedAsSCGIFramesOne(t *testing.T) {
	t.Parallel()

	if got, want := string(scgiRequest([]byte("<call/>"), false)), "46:CONTENT_LENGTH\x007\x00SCGI\x001\x00CONTENT_TYPE\x00text/xml\x00,<call/>"; got != want {
		t.Errorf("framed %q, want %q", got, want)
	}
	if got := string(scgiRequest([]byte("<call/>"), true)); !strings.HasPrefix(got, "69:CONTENT_LENGTH\x007\x00") || !strings.Contains(got, "UNTRUSTED_CONNECTION\x001\x00,") {
		t.Errorf("framed %q, want the mark for a caller rTorrent does not trust", got)
	}
}

// rTorrent's answer over SCGI is read through its headers, and one that is refused or cut off says so.
func TestAnAnswerOverSCGIIsReadThroughItsHeaders(t *testing.T) {
	t.Parallel()

	var got []byte
	keep := func(r io.Reader) { got, _ = io.ReadAll(r) }
	if err := scgiAnswer(strings.NewReader("Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: 7\r\n\r\n<call/>"), keep); err != nil || string(got) != "<call/>" {
		t.Errorf("read %q (%v)", got, err)
	}
	// what the reader leaves is read too, to hold it to its length
	if err := scgiAnswer(strings.NewReader("Content-Length: 9\r\n\r\n<call/>  "), func(io.Reader) {}); err != nil {
		t.Errorf("an answer the reader left part of: %v", err)
	}

	for _, tc := range []struct{ name, answer, want string }{
		{"nothing", "", "hung up without answering"},
		{"headers that do not read", "Status 200\r\n\r\n", "no headers that read"},
		{"a refusal", "Status: 400 Bad Request\r\n\r\n", "400 Bad Request"},
		{"cut off", "Content-Length: 70\r\n\r\n<call/>", "7 bytes of 70"},
	} {
		if err := scgiAnswer(strings.NewReader(tc.answer), keep); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}

	if err := scgiAnswer(io.MultiReader(strings.NewReader("Status: 200 OK\r\n\r\n"), io.LimitReader(zeros{}, MaxAnswer+10)), func(r io.Reader) { _, _ = answer(r) }); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an answer larger than MaxAnswer: %v", err)
	}
	if err := scgiAnswer(io.MultiReader(strings.NewReader("Status: 200 OK\r\n\r\n<ca"), failing{}), func(r io.Reader) { _, _ = answer(r) }); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("an answer cut off by the connection: %v", err)
	}
}

// zeros is endless zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)

	return len(p), nil
}

// failing is a connection that went away.
type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// The arguments a caller lays out as Arguments are spread among the others, and no other list is.
func TestArgumentsAreSpreadAndNoOtherList(t *testing.T) {
	t.Parallel()

	got := spread([]any{"", Arguments{"main", "d.hash="}, []string{"kept", "whole"}, Arguments{}})
	if fmt.Sprint(got) != "[ main d.hash= [kept whole]]" {
		t.Errorf("spread to %q", got)
	}

	var b bytes.Buffer
	if err := writeValue(&b, reflect.ValueOf(nil), 0); err != nil || b.String() != `<value><string></string></value>` {
		t.Errorf("nothing is written as %q (%v), want empty text", b.String(), err)
	}
}

// conn is a connection whose every call rTorrent answers with body, or fails with err.
func conn(body string, err error) *Conn {
	return &Conn{timeout: DefaultTimeout, send: func(_ context.Context, _ []byte, read func(io.Reader)) error {
		if err != nil {
			return err
		}
		read(strings.NewReader(body))

		return nil
	}}
}

// An answer that reads as XML-RPC but not as JSON, or does not read at all, says which command it answered.
func TestACallWhoseAnswerDoesNotReadNamesTheCommand(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, body, want string }{
		{"not XML-RPC", `<html/>`, "d.name: the answer holds <html>"},
		{"a fraction JSON has no word for", string(response(`<double>NaN</double>`)), "d.name: json: unsupported value"},
	} {
		if err := conn(tc.body, nil).Call(t.Context(), "d.name", nil, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}
	if err := conn("", nil).Call(t.Context(), "d.<name>", []any{func() {}}, nil); err == nil || !strings.Contains(err.Error(), "cannot be sent") {
		t.Errorf("a call that cannot be written: %v", err)
	}
}

// A multicall that is not answered as XML-RPC answers one is an error for the whole of it, and an answer of one command that is not as
// XML-RPC answers one is an error for that command alone.
func TestAMulticallAnsweredWronglySaysWhere(t *testing.T) {
	t.Parallel()

	two := []Request{{Method: "d.name", Params: []any{""}}, {Method: "d.hash"}}
	for _, tc := range []struct {
		name     string
		requests []Request
		into     []any
		body     string
		err      error
		want     string
	}{
		{"fewer places than requests", two, []any{nil}, "", nil, "2 requests and 1 places"},
		{"a request with no command", []Request{{}}, nil, "", nil, "request 0 names no command"},
		{"a connection that failed", two, nil, "", errors.New("connection refused"), "connection refused"},
		{"an answer that is not a list", two, nil, string(response(`<string>x</string>`)), nil, "answered text, not a list"},
		{"too few answers", two, nil, string(response(`<array><data><value><array><data><value><string>a</string></value></data></array></value></data></array>`)), nil, "2 requests answered 1 times"},
	} {
		if _, err := conn(tc.body, tc.err).Multicall(t.Context(), tc.requests, tc.into); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.want)
		}
	}

	for value, kind := range map[string]string{`<i8>1</i8>`: "a number", `<nil/>`: "nothing", `<boolean>1</boolean>`: "true or false", `<struct></struct>`: "a record", `loose`: "text"} {
		if _, err := conn(string(response(value)), nil).Multicall(t.Context(), two, nil); err == nil || !strings.Contains(err.Error(), "answered "+kind+", not a list") {
			t.Errorf("a multicall answered %s: %v, want it to say %s", value, err, kind)
		}
	}
	for body, want := range map[string]string{
		`<methodResponse><params><param><value><array><data><value><i8>1`:         "cut off",
		string(response(`<array><value/></array>`)):                               "where XML-RPC has <data>",
		string(response(`<array><data></data></array><i8>2</i8>`)):                "after its own type",
		string(response(`<array><data><value><i8>x</i8></value></data></array>`)): "as a number",
		string(response(`<array><data><member/></data></array>`)):                 "where XML-RPC has a value",
		`<methodResponse><params><param><value><date/>`:                           "no such value",
		`<methodResponse><params><param><value><str`:                              "cut off",
		`<methodResponse><fault><value><struct><member><name>faultCode</name><value><i8>-506</i8></value></member></struct></value></fault></methodResponse>`: "code -506",
	} {
		if _, err := conn(body, nil).Multicall(t.Context(), two, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a multicall answered %s: %v, want an error saying %q", body, err, want)
		}
	}

	var noted []string
	c := conn(string(response(`<array><data>`+
		`<value><array><data><value><string>a</string></value><value><string>b</string></value></data></array></value>`+
		`<value><array><data><value><double>NaN</double></value></data></array></value>`+
		`<value><struct><member><name>dht</name><value><string>off</string></value></member></struct></value>`+
		`<value><string>loose</string></value>`+
		`<value><array><data><value><string>kept</string></value></data></array></value>`+
		`</data></array>`)), nil)
	c.answers = func(method string, _ json.RawMessage) { noted = append(noted, method) }
	requests := []Request{{Method: "d.name"}, {Method: "d.ratio"}, {Method: "dht.statistics"}, {Method: "d.hash"}, {Method: "d.custom1"}}
	errs, err := c.Multicall(t.Context(), requests, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"answered 2 values in a multicall", "json: unsupported value", "a record in a multicall that is not a refusal", "answered text in a multicall", ""} {
		if got := fmt.Sprint(errs[i]); (want == "" && errs[i] != nil) || !strings.Contains(got, want) {
			t.Errorf("%s: %v, want an error saying %q", requests[i].Method, errs[i], want)
		}
	}
	if fmt.Sprint(noted) != "[d.custom1]" {
		t.Errorf("handed on the answers of %v, want d.custom1's alone", noted)
	}
}

// A web address that does not read is an error before anything is sent.
func TestAWebAddressThatDoesNotReadIsNotSentTo(t *testing.T) {
	t.Parallel()

	if err := overHTTP("http://[::1", Options{})(t.Context(), nil, func(io.Reader) {}); err == nil {
		t.Error("an address with no closing ] was sent to")
	}
}
