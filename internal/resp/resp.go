// Package resp implements the part of the Redis serialization protocol that noshow speaks, on both sides of the wire: RESP2, and the four things
// of RESP3 without which today's client libraries refuse to connect (null, push, map, and saying hello).
//
// Limits are deliberately small: noshow stores names and times, not documents, so a client that needs more is a broken client or an attacker.
package resp

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	MaxInline  = 64 << 10 // bytes in a command typed as plain text
	MaxBulk    = 64 << 10 // bytes in one argument
	MaxArgs    = 64 << 10 // arguments in one command: enough for "SEEN" with a whole fleet
	MaxCommand = 8 << 20  // bytes of all the arguments together
	maxDepth   = 8        // nesting of arrays in a reply
)

// ProtocolError means the peer is not speaking RESP: tell it and hang up.
type ProtocolError string

func (e ProtocolError) Error() string { return "Protocol error: " + string(e) }

// ErrHTTP means a browser or an HTTP library is talking to us. Never execute what follows: see "cross-protocol scripting".
var ErrHTTP = errors.New("this is not an HTTP port")

// Reader reads commands (server side) or replies (client side).
type Reader struct {
	Limit int // bytes that one command may have in all; at first MaxCommand

	br     *bufio.Reader
	first  bool
	inline bool
}

func NewReader(r io.Reader) *Reader {
	return &Reader{Limit: MaxCommand, br: bufio.NewReaderSize(r, 4<<10), first: true}
}

// Inline reports whether the last command came as plain text. That is how people type, and also how a web page or a careless HTTP library
// can be made to talk to a port that is none of their business.
func (r *Reader) Inline() bool { return r.inline }

// Buffered reports whether more input has already arrived, so that a server can answer a pipeline with a single write.
func (r *Reader) Buffered() bool { return r.br.Buffered() > 0 }

// Command returns the next command: name and arguments. Empty commands are skipped, as Redis does.
func (r *Reader) Command() ([]string, error) {
	for {
		c, err := r.br.ReadByte()
		if err != nil {
			return nil, err
		}
		var args []string
		r.inline = c != '*'
		if r.inline {
			if err = r.br.UnreadByte(); err != nil {
				return nil, err
			}
			args, err = r.text()
		} else {
			args, err = r.array()
		}
		if err != nil {
			return nil, unexpected(err)
		}
		if len(args) > 0 {
			r.first = false
			return args, nil
		}
	}
}

func (r *Reader) array() ([]string, error) {
	n, err := r.length(min(MaxArgs, r.Limit), "multibulk")
	if err != nil || n <= 0 {
		return nil, err
	}
	args := make([]string, 0, min(n, 16)) // n is only a promise: do not allocate on trust
	total := 0
	for range n {
		c, err := r.br.ReadByte()
		if err != nil {
			return nil, err
		}
		if c != '$' {
			return nil, ProtocolError(fmt.Sprintf("expected '$', got '%s'", printable(c)))
		}
		size, err := r.length(min(MaxBulk, r.Limit), "bulk")
		if err != nil {
			return nil, err
		}
		if size < 0 {
			return nil, ProtocolError("invalid bulk length")
		}
		if total += size; total > r.Limit {
			return nil, ProtocolError("command too long")
		}
		s, err := r.exactly(size)
		if err != nil {
			return nil, err
		}
		args = append(args, s)
	}
	return args, nil
}

// exactly reads size bytes and the CRLF that must follow them.
func (r *Reader) exactly(size int) (string, error) {
	buf := make([]byte, size+2)
	if _, err := io.ReadFull(r.br, buf); err != nil {
		return "", err
	}
	if buf[size] != '\r' || buf[size+1] != '\n' {
		return "", ProtocolError("expected CRLF after bulk")
	}
	return string(buf[:size]), nil
}

func (r *Reader) length(limit int, what string) (int, error) {
	s, err := r.line(32)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > limit || n < -1 {
		return 0, ProtocolError("invalid " + what + " length")
	}
	return n, nil
}

// line returns the rest of the line, without its CR LF or bare LF.
func (r *Reader) line(limit int) (string, error) {
	var b []byte
	for {
		part, err := r.br.ReadSlice('\n')
		b = append(b, part...)
		if len(b) > limit+2 {
			return "", ProtocolError("line too long")
		}
		if err == nil {
			break
		}
		if err != bufio.ErrBufferFull {
			return "", err
		}
	}
	b = b[:len(b)-1]
	if len(b) > 0 && b[len(b)-1] == '\r' {
		b = b[:len(b)-1]
	}
	return string(b), nil
}

func (r *Reader) text() ([]string, error) {
	s, err := r.line(min(MaxInline, r.Limit))
	if err != nil {
		return nil, err
	}
	if looksLikeHTTP(s, r.first) {
		return nil, ErrHTTP
	}
	args, err := Split(s)
	if err != nil {
		return nil, ProtocolError(err.Error())
	}
	return args, nil
}

func looksLikeHTTP(s string, first bool) bool {
	word, rest, _ := strings.Cut(s, " ")
	if first && (strings.Contains(s, " HTTP/") || strings.EqualFold(word, "GET") && strings.HasPrefix(rest, "/")) {
		return true
	}
	return strings.EqualFold(word, "Host:") || strings.EqualFold(word, "POST")
}

// Split breaks a line into words. Words can be quoted: "with \n, \" and \x41 escapes" or 'literally'.
func Split(s string) ([]string, error) {
	var args []string
	for i := 0; ; {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i == len(s) {
			return args, nil
		}
		var word []byte
		for i < len(s) && !isSpace(s[i]) {
			q := s[i]
			if q != '"' && q != '\'' {
				word = append(word, q)
				i++
				continue
			}
			i++
			closed := false
			for i < len(s) && !closed {
				switch c := s[i]; {
				case c == q:
					closed = true
					i++
				case c == '\\' && i+1 < len(s) && (q == '"' || s[i+1] == '\''):
					var b byte
					b, i = unescape(s, i+1)
					word = append(word, b)
				default:
					word = append(word, c)
					i++
				}
			}
			if !closed || (i < len(s) && !isSpace(s[i])) {
				return nil, errors.New("unbalanced quotes in request")
			}
		}
		args = append(args, string(word))
	}
}

// unescape decodes the escape whose letter is at s[i] and returns the index after it.
func unescape(s string, i int) (byte, int) {
	switch c := s[i]; c {
	case 'n':
		return '\n', i + 1
	case 'r':
		return '\r', i + 1
	case 't':
		return '\t', i + 1
	case 'a':
		return '\a', i + 1
	case 'b':
		return '\b', i + 1
	case 'x':
		if i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				return byte(v), i + 3
			}
		}
		return 'x', i + 1
	default:
		return c, i + 1
	}
}

func isSpace(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') || c == 0 }

func printable(c byte) string { return strings.Trim(strconv.QuoteToASCII(string(rune(c))), `"`) }

// A peer that hangs up in the middle of a message is not the same as one that leaves between two.
func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Values in a reply: nil, string (bulk), int64, Status, Error, []any, and two that become plain arrays for a RESP2 client: Map (key, value,
// key, value...) and Push (a message the client did not ask for).
type (
	Status string
	Error  string
	Map    []any
	Push   []any
)

func (e Error) Error() string { return string(e) }

// Reply reads one reply of any type.
func (r *Reader) Reply() (any, error) { return r.reply(0) }

func (r *Reader) reply(depth int) (any, error) {
	c, err := r.br.ReadByte()
	if err != nil {
		return nil, err
	}
	switch c {
	case '+', '-', ':':
		s, err := r.line(MaxInline)
		if err != nil {
			return nil, unexpected(err)
		}
		switch c {
		case '+':
			return Status(s), nil
		case '-':
			return Error(s), nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, ProtocolError("invalid integer")
		}
		return n, nil
	case '$':
		size, err := r.length(MaxCommand, "bulk")
		if err != nil || size < 0 {
			return nil, unexpected(err)
		}
		s, err := r.exactly(size)
		if err != nil {
			return nil, unexpected(err)
		}
		return s, nil
	case '_':
		if s, err := r.line(0); err != nil || s != "" {
			return nil, unexpected(cmp.Or(err, error(ProtocolError("invalid null"))))
		}
		return nil, nil
	case '*', '>', '%':
		n, err := r.length(MaxCommand, "multibulk")
		if err != nil || n < 0 {
			return nil, unexpected(err)
		}
		if depth == maxDepth {
			return nil, ProtocolError("reply nested too deeply")
		}
		if c == '%' {
			n *= 2
		}
		list := make([]any, 0, min(n, 64))
		for range n {
			v, err := r.reply(depth + 1)
			if err != nil {
				return nil, unexpected(err)
			}
			list = append(list, v)
		}
		switch c {
		case '>':
			return Push(list), nil
		case '%':
			return Map(list), nil
		}
		return list, nil
	}
	return nil, ProtocolError(fmt.Sprintf("unknown reply type '%s'", printable(c)))
}

// Writer writes commands or replies. Nothing is sent until Flush.
type Writer struct {
	bw    *bufio.Writer
	Resp3 bool // the client said HELLO 3
}

func NewWriter(w io.Writer) *Writer { return &Writer{bw: bufio.NewWriterSize(w, 4<<10)} }

func (w *Writer) Flush() error { return w.bw.Flush() }

// Value writes a reply.
func (w *Writer) Value(v any) {
	switch v := v.(type) {
	case nil:
		if w.Resp3 {
			w.bw.WriteString("_\r\n")
		} else {
			w.bw.WriteString("$-1\r\n")
		}
	case string:
		w.head('$', int64(len(v)))
		w.bw.WriteString(v)
		w.bw.WriteString("\r\n")
	case int:
		w.head(':', int64(v))
	case int64:
		w.head(':', v)
	case Status:
		w.text('+', string(v))
	case Error:
		w.text('-', string(v))
	case []any:
		w.list('*', len(v), v)
	case Push:
		w.list(w.either('>'), len(v), v)
	case Map:
		if w.Resp3 {
			w.list('%', len(v)/2, v)
		} else {
			w.list('*', len(v), v)
		}
	case []string:
		w.Command(v...)
	default:
		panic(fmt.Sprintf("resp: cannot write a %T", v))
	}
}

func (w *Writer) list(kind byte, n int, v []any) {
	w.head(kind, int64(n))
	for _, x := range v {
		w.Value(x)
	}
}

func (w *Writer) either(resp3 byte) byte {
	if w.Resp3 {
		return resp3
	}
	return '*'
}

// Command writes a command as an array of bulk strings, the form every server accepts.
func (w *Writer) Command(args ...string) {
	w.head('*', int64(len(args)))
	for _, a := range args {
		w.Value(a)
	}
}

func (w *Writer) head(kind byte, n int64) {
	var buf [24]byte
	b := strconv.AppendInt(append(buf[:0], kind), n, 10)
	w.bw.Write(append(b, '\r', '\n'))
}

// Status and error lines cannot contain line breaks: a key name inside an error message must not be able to forge a second reply.
func (w *Writer) text(kind byte, s string) {
	w.bw.WriteByte(kind)
	w.bw.WriteString(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, s))
	w.bw.WriteString("\r\n")
}

// Print shows a reply so that both people and scripts can read it: one thing on each line.
func Print(out io.Writer, v any) {
	switch v := v.(type) {
	case nil:
		fmt.Fprintln(out, "(nil)")
	case []string:
		for _, x := range v {
			Print(out, x)
		}
	case string:
		fmt.Fprintln(out, strings.TrimRight(strings.ReplaceAll(v, "\r\n", "\n"), "\n"))
	case []any:
		for _, x := range v {
			if row, ok := x.([]any); ok {
				var cells []string
				for _, c := range row {
					cells = append(cells, fmt.Sprint(c))
				}
				x = strings.Join(cells, "  ")
			}
			Print(out, x)
		}
	default:
		fmt.Fprintln(out, v)
	}
}
