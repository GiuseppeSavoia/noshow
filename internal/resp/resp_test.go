package resp

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCommand(t *testing.T) {
	for in, want := range map[string][]string{
		"*2\r\n$4\r\nSEEN\r\n$3\r\na b\r\n":     {"SEEN", "a b"},
		"*1\r\n$0\r\n\r\n":                      {""},
		"SEEN  backup:mac \r\n":                 {"SEEN", "backup:mac"},
		"seen \"two words\\t\\x41\" 'it\\'s'\n": {"seen", "two words\tA", "it's"},
		"\r\n\r\n*0\r\n*-1\r\nPING\r\n":         {"PING"},
		"*2\r\n$4\r\nSEEN\r\n$4\r\na\r\nb\r\n":  {"SEEN", "a\r\nb"},
		"GET http\r\n":                          {"GET", "http"},
		"SEEN \"\"\r\n":                         {"SEEN", ""},
		"SEEN \"\\xZZ\"\r\n":                    {"SEEN", "xZZ"},
	} {
		for name, r := range map[string]io.Reader{"whole": strings.NewReader(in), "byte by byte": iotest.OneByteReader(strings.NewReader(in))} {
			got, err := NewReader(r).Command()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%q (%s): got %q, %v; want %q", in, name, got, err, want)
			}
		}
	}
}

func TestCommandErrors(t *testing.T) {
	var protocol ProtocolError
	for _, in := range []string{
		"*x\r\n", "*99999999\r\n", "*1\r\n+OK\r\n", "*1\r\n$-1\r\n", "*1\r\n$70000\r\n", "*1\r\n$1\r\nab\r\n", "*-2\r\n", "SEEN \"open\r\n", "SEEN 'a'b\r\n",
		strings.Repeat("a", MaxInline+10) + "\r\n", "*1\r\n$1" + strings.Repeat("0", 100),
	} {
		if _, err := NewReader(strings.NewReader(in)).Command(); !errors.As(err, &protocol) {
			t.Errorf("%.40q: got %v, want a protocol error", in, err)
		}
	}
	for _, in := range []string{"*2\r\n$4\r\nSEEN\r\n", "*1\r\n$4\r\nSE", "*1", "PING"} {
		if _, err := NewReader(strings.NewReader(in)).Command(); err != io.ErrUnexpectedEOF {
			t.Errorf("%q: got %v, want unexpected EOF", in, err)
		}
	}
	if _, err := NewReader(strings.NewReader("")).Command(); err != io.EOF {
		t.Errorf("a peer that leaves between commands: got %v, want EOF", err)
	}
}

// A web page can make a browser send any body to localhost. The body must never reach the command parser.
func TestHTTPIsRefused(t *testing.T) {
	for _, in := range []string{
		"GET /seen HTTP/1.1\r\nHost: localhost:6677\r\n\r\n",
		"POST / HTTP/1.1\r\nContent-Type: text/plain\r\n\r\nFORGET *\r\n",
		"PUT /x HTTP/1.0\r\n\r\n",
		"OPTIONS * HTTP/1.1\r\n\r\n",
		"\r\npost / x\r\n",
		"Host: localhost\r\n",
	} {
		if args, err := NewReader(strings.NewReader(in)).Command(); err != ErrHTTP {
			t.Errorf("%.30q: got %q, %v; want ErrHTTP", in, args, err)
		}
	}
}

func TestTotalSizeIsLimited(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	arg := strings.Repeat("x", MaxBulk)
	args := make([]string, MaxCommand/MaxBulk+1)
	for i := range args {
		args[i] = arg
	}
	w.Command(args...)
	w.Flush()
	var protocol ProtocolError
	if _, err := NewReader(&b).Command(); !errors.As(err, &protocol) {
		t.Errorf("got %v, want a protocol error", err)
	}
}

func TestReplyRoundTrip(t *testing.T) {
	in := []any{nil, "", "a\r\nb", int64(-7), Status("OK"), Error("ERR no such key"), []any{}, []any{"x", []any{int64(1), nil}}}
	var b bytes.Buffer
	w := NewWriter(&b)
	for _, v := range in {
		w.Value(v)
	}
	w.Flush()
	r := NewReader(iotest.HalfReader(&b))
	for _, want := range in {
		if got, err := r.Reply(); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %#v, %v; want %#v", got, err, want)
		}
	}
	if _, err := r.Reply(); err != io.EOF {
		t.Errorf("got %v, want EOF", err)
	}
}

func TestResp3(t *testing.T) {
	in := []any{nil, Map{"proto", int64(3), "modules", []any{}}, Push{"message", "missing", "backup"}}
	for resp3, want := range map[bool][]any{
		true:  in,
		false: {nil, []any{"proto", int64(3), "modules", []any{}}, []any{"message", "missing", "backup"}},
	} {
		var b bytes.Buffer
		w := NewWriter(&b)
		w.Resp3 = resp3
		for _, v := range in {
			w.Value(v)
		}
		w.Flush()
		if first := b.String()[0]; (first == '_') != resp3 {
			t.Errorf("resp3 %v: nil begins with %q", resp3, first)
		}
		r := NewReader(&b)
		for _, x := range want {
			if got, err := r.Reply(); err != nil || !reflect.DeepEqual(got, x) {
				t.Errorf("resp3 %v: got %#v, %v; want %#v", resp3, got, err, x)
			}
		}
	}
}

func TestErrorsCannotForgeReplies(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.Value(Error("ERR no such key 'a\r\n+OK\r\n'"))
	w.Flush()
	r := NewReader(&b)
	if _, err := r.Reply(); err != nil {
		t.Fatal(err)
	}
	if v, err := r.Reply(); err != io.EOF {
		t.Errorf("a second reply came out of one error: %#v, %v", v, err)
	}
}

func TestReplyErrors(t *testing.T) {
	for _, in := range []string{"?", ":x\r\n", "$5\r\nab", "*2\r\n:1\r\n", strings.Repeat("*1\r\n", 100), "$-5\r\n"} {
		if v, err := NewReader(strings.NewReader(in)).Reply(); err == nil || err == io.EOF {
			t.Errorf("%.20q: got %#v, %v; want an error", in, v, err)
		}
	}
}

// Whatever arrives, the reader must not panic, and what it accepts must survive being written and read again.
func FuzzCommand(f *testing.F) {
	for _, s := range []string{"*2\r\n$4\r\nSEEN\r\n$1\r\na\r\n", "SEEN 'a b' \"\\x41\"\r\n", "*1\r\n$65536\r\n", "PING\r\nPING\r\n", "*3\r\n$0\r\n\r\n$0\r\n\r\n$0\r\n\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		r := NewReader(bytes.NewReader(in))
		for {
			args, err := r.Command()
			if err != nil {
				return
			}
			var b bytes.Buffer
			w := NewWriter(&b)
			w.Command(args...)
			w.Flush()
			if again, err := NewReader(&b).Command(); err != nil || !reflect.DeepEqual(again, args) {
				t.Fatalf("%q became %q, %v", args, again, err)
			}
		}
	})
}

func FuzzReply(f *testing.F) {
	for _, s := range []string{"+OK\r\n", "*2\r\n$1\r\na\r\n:5\r\n", "$-1\r\n", "-ERR\r\n", "%1\r\n+a\r\n_\r\n", ">1\r\n:1\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) { NewReader(bytes.NewReader(in)).Reply() })
}
