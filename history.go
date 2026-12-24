package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/server"
	"github.com/GiuseppeSavoia/noshow/internal/when"
)

// An arrival is a line of a file such as those that people already have: a time and a name.
type arrival struct {
	at  int64
	key string
}

// history reads arrivals from the file named in args, or from in, and hands them to use, sorted by time.
func history(args []string, in io.Reader, use func([]arrival) error) error {
	if len(args) > 1 {
		return errors.New("one file at a time, please")
	}
	if len(args) == 1 && args[0] != "-" {
		f, err := os.Open(args[0])
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	list, err := parse(in)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New(`there are no arrivals there: every line must be "time,key", such as 2026-12-24T02:04:11Z,backup:nightly`)
	}
	return use(list)
}

func parse(in io.Reader) ([]arrival, error) {
	var list []arrival
	lines := bufio.NewScanner(in)
	names := map[string]string{} // one copy of each
	for n := 1; lines.Scan(); n++ {
		text := strings.TrimSpace(lines.Text())
		if text == "" {
			continue
		}
		cut := strings.IndexAny(text, ",;\t")
		if cut < 0 {
			cut = strings.LastIndexByte(text, ' ') // the time may have a space in it, the key does not
		}
		if cut < 0 {
			return nil, fmt.Errorf(`line %d: "time,key" was expected, not "%s"`, n, engine.Clip(text))
		}
		field := func(s string) string { return strings.Trim(strings.TrimSpace(s), `"`) }
		t, err := when.ParseTime(field(text[:cut]), time.UTC)
		if err != nil {
			if n == 1 {
				continue // a header
			}
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		key := field(text[cut+1:])
		if err := engine.CheckKey(key); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if _, known := names[key]; !known {
			names[key] = strings.Clone(key)
		}
		list = append(list, arrival{t.UnixMilli(), names[key]})
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b arrival) int { return cmp.Compare(a.at, b.at) })
	return list, nil
}

// replay lives through the arrivals again, as if noshow had been there, and tells what it would have said.
func replay(list []arrival, out io.Writer) error {
	w := bufio.NewWriter(out)
	defer w.Flush()
	e := engine.New()
	var news []engine.Event
	e.OnEvent = func(ev engine.Event) { news = append(news, ev) }
	j := server.NewJournal(e, func(at int64, line string) { fmt.Fprintf(w, "%s  %s\n", engine.Clock(at), line) })
	tell := func() { j.Note(news); news = news[:0] }
	for _, a := range list {
		e.Advance(a.at)
		tell()
		e.Seen(a.key, a.at)
		tell()
	}
	from, to := list[0].at, list[len(list)-1].at
	if j.Absences() > 0 {
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "%s of %s from %s to %s: %s, %d not over\n", count(len(list), "arrival"), count(e.Len(), "key"), engine.Clock(from), engine.Clock(to), count(j.Absences(), "absence"), j.Open())
	everybody := func(string) bool { return true }
	if _, by := e.Count(everybody); by[engine.Learning] > 0 {
		fmt.Fprintf(w, "%s came too few times to be judged\n", count(by[engine.Learning], "key"))
	}
	before := len(e.Missing(everybody))
	e.Advance(max(to, time.Now().UnixMilli()))
	if after := e.Missing(everybody); len(after) > before {
		fmt.Fprintf(w, "if nothing has come since then, %s missing now: %s\n", are(len(after), "key"), engine.Some(after))
	}
	return w.Flush()
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func are(n int, what string) string {
	if n == 1 {
		return "1 " + what + " is"
	}
	return fmt.Sprintf("%d %ss are", n, what)
}

// load sends the arrivals to the server. Those that it knows already are ignored, so it can be done twice.
func load(addr string, list []arrival, out io.Writer) error {
	if !slices.ContainsFunc(list, func(a arrival) bool { return a.at%when.Day.Milliseconds() != 0 }) {
		return errors.New("every time in the file is midnight: those are dates, and noshow would learn to expect everybody at midnight")
	}
	l, err := connect(addr)
	if err != nil {
		return err
	}
	defer l.conn.Close()
	keys, news := map[string]bool{}, int64(0)
	for rest := list; len(rest) > 0; {
		some := rest[:min(500, len(rest))]
		rest = rest[len(some):]
		l.conn.SetDeadline(time.Now().Add(replyTime))
		for _, a := range some {
			keys[a.key] = true
			l.w.Command("SEEN", a.key, "AT", time.UnixMilli(a.at).UTC().Format(time.RFC3339Nano))
		}
		if err := l.w.Flush(); err != nil {
			return l.lost(err)
		}
		for range some {
			v, err := l.reply()
			if err != nil {
				return err
			}
			n, _ := v.(int64)
			news += n
		}
	}
	fmt.Fprintf(out, "%s of %s, %d of them new\n", count(len(list), "arrival"), count(len(keys), "key"), news)
	return nil
}
