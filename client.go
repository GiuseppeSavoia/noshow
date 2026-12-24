package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/resp"
)

const (
	connectTime = 2 * time.Second
	replyTime   = 10 * time.Second // whatever happens, a cron job is not held up for longer
)

// refusal is an error that the server has answered with.
type refusal struct{ text string }

func (r refusal) Error() string { return strings.TrimPrefix(r.text, "ERR ") }

// line is a connection to the server.
type line struct {
	conn net.Conn
	r    *resp.Reader
	w    *resp.Writer
}

func connect(addr string) (*line, error) {
	conn, err := net.DialTimeout("tcp", addr, connectTime)
	if err != nil {
		return nil, fmt.Errorf("nobody answers at %s, start it with: noshow serve", addr)
	}
	l := &line{conn, resp.NewReader(conn), resp.NewWriter(conn)}
	if password := os.Getenv("NOSHOW_PASSWORD"); password != "" {
		if _, err := l.ask("AUTH", password); err != nil && err.Error() != "this server has no password" {
			conn.Close()
			return nil, err
		}
	}
	return l, nil
}

func (l *line) ask(args ...string) (any, error) {
	l.conn.SetDeadline(time.Now().Add(replyTime))
	l.w.Command(args...)
	if err := l.w.Flush(); err != nil {
		return nil, l.lost(err)
	}
	return l.reply()
}

func (l *line) reply() (any, error) {
	v, err := l.r.Reply()
	if err != nil {
		return nil, l.lost(err)
	}
	if no, ok := v.(resp.Error); ok {
		return nil, refusal{string(no)}
	}
	return v, nil
}

func (l *line) lost(err error) error {
	if wrong := resp.ProtocolError(""); errors.As(err, &wrong) {
		return fmt.Errorf("what answers at %s is not noshow", l.conn.RemoteAddr())
	}
	return fmt.Errorf("no answer from %s: %w", l.conn.RemoteAddr(), err)
}

// send does what the command line says.
func send(addr string, args []string, out io.Writer) error {
	l, err := connect(addr)
	if err != nil {
		return err
	}
	defer l.conn.Close()
	v, err := l.ask(args...)
	if err != nil {
		return err
	}
	switch strings.ToUpper(args[0]) {
	case "SEEN": // cron sends a mail for everything that is printed
		return nil
	case "SUBSCRIBE":
		return l.listen(len(args)-2, out)
	}
	show(out, v)
	return nil
}

// listen prints messages until the server goes. The first replies only confirm the channels.
func (l *line) listen(confirmations int, out io.Writer) error {
	for {
		l.conn.SetDeadline(time.Time{})
		v, err := l.reply()
		if err != nil {
			return err
		}
		if confirmations > 0 {
			confirmations--
		} else if m, ok := v.([]any); ok && len(m) == 3 {
			fmt.Fprintf(out, "%v  %v\n", m[1], m[2])
		}
	}
}

// show prints a reply so that both people and scripts can read it: one thing on each line.
func show(out io.Writer, v any) {
	switch v := v.(type) {
	case nil:
		fmt.Fprintln(out, "(nil)")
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
			show(out, x)
		}
	default:
		fmt.Fprintln(out, v)
	}
}
