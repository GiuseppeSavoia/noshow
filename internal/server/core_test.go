package server

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/store"
)

// memory is a file system that never fails. The one that does is in the tests of the store.
type memory map[string]*memFile

type memFile struct{ b []byte }

func (m memory) Open(p string) (store.File, error) {
	if m[p] == nil {
		return nil, os.ErrNotExist
	}
	return m[p], nil
}
func (m memory) Create(p string) (store.File, error) { m[p] = &memFile{}; return m[p], nil }
func (m memory) Rename(a, b string) error            { m[b] = m[a]; delete(m, a); return nil }
func (m memory) Remove(p string) error               { delete(m, p); return nil }
func (m memory) SyncDir(string) error                { return nil }
func (m memory) Same(p string, f store.File) (bool, error) {
	if m[p] == nil {
		return false, os.ErrNotExist
	}
	return m[p] == f, nil
}
func (f *memFile) Size() (int64, error)                   { return int64(len(f.b)), nil }
func (f *memFile) Sync() error                            { return nil }
func (f *memFile) Close() error                           { return nil }
func (f *memFile) ReadAt(b []byte, at int64) (int, error) { return bytes.NewReader(f.b).ReadAt(b, at) }
func (f *memFile) WriteAt(b []byte, at int64) (int, error) {
	f.b = append(f.b[:at], b...)
	return len(b), nil
}

var _ io.ReaderAt = (*memFile)(nil)

func at(now int64) func() int64 { return func() int64 { return now } }

func state(e *engine.Engine) string {
	var b strings.Builder
	e.Save(func(r []byte) { fmt.Fprintf(&b, "%x\n", r) })
	return b.String()
}

const (
	second = int64(1000)
	minute = 60 * second
	hour   = 60 * minute
	day    = 24 * hour
	start  = int64(1_767_571_200_000) // 2026-01-05T00:00:00Z, a Monday
)

// TestReplay does everything that can be done to a core, in random order, and reads the file at random moments: what is read must be exactly
// what is in memory, and the news must be the same, whether time passed in one step or in many.
func TestReplay(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 60
	}
	for seed := range uint64(seeds) {
		r := rand.New(rand.NewPCG(seed, 9))
		fs := memory{}
		now := start
		c, err := openCore(fs, "db", at(now))
		if err != nil {
			t.Fatal(err)
		}
		pace := []int64{second, minute, hour, 6 * hour}[r.IntN(4)]
		names := make([]string, 3+r.IntN(12))
		for i := range names {
			names[i] = fmt.Sprintf("%s:%d", []string{"a", "b", "c:d"}[r.IntN(3)], i)
		}
		pick := func() string { return names[r.IntN(len(names))] }
		var told []engine.Event
		for step := range 400 {
			now += r.Int64N(2*pace) + 1
			switch what := r.IntN(100); {
			case what < 60:
				c.do(recSeen, now, []int64{now}, names[:1+r.IntN(len(names))]...)
			case what < 65:
				c.do(recSeen, now, []int64{now - r.Int64N(20*pace)}, pick())
			case what < 68:
				c.do(recEvery, now, []int64{pace * (1 + r.Int64N(9)), pace}, pick())
			case what < 71:
				c.do(recBy, now, []int64{now + r.Int64N(30*pace)}, pick())
			case what < 73:
				c.do(recAuto, now, nil, pick())
			case what < 75:
				c.do(recDelete, now, nil, pick())
			case what < 78:
				from := now
				now += r.Int64N(40 * pace)
				c.blind(from, now)
			case what < 79:
				missing := c.e.Missing(func(string) bool { return true })
				if n := len(missing); n > 0 {
					c.do(recTold, now, []int64{int64(step)}, missing[:1+r.IntN(n)]...)
				}
				c.do(recUntold, now, nil, pick())
			case what < 80:
				if err := c.tick(); err != nil {
					t.Fatal(err)
				}
			case what < 81:
				if err := c.s.Rewrite(c.snapshot); err != nil {
					t.Fatal(err)
				}
			default:
				c.advance(now)
			}
			news, err := c.commit()
			if err != nil {
				t.Fatal(err)
			}
			told = append(told, news...)
			if len(news) == 0 && r.IntN(20) > 0 {
				continue
			}
			// The power goes now. What was told must be in the file.
			again := newCore(fs, "db")
			if torn, err := store.Load(fs, "db", func(r store.Record) error { _, err := again.apply(r); return err }); err != nil || torn > 0 {
				t.Fatalf("seed %d, step %d: %v, %d torn", seed, step, err, torn)
			}
			if again.e.Now() > c.e.Now() || len(news) > 0 && again.e.Now() < news[len(news)-1].At {
				t.Fatalf("seed %d, step %d: the file ends at %d, the present is %d, the news of %v", seed, step, again.e.Now(), c.e.Now(), news)
			}
			for _, n := range news {
				if s, ok := again.e.Status(n.Key); ok && n.Missing && n.Key != "" && s != engine.Missing && !slices.ContainsFunc(news, func(x engine.Event) bool { return x.Key == n.Key && !x.Missing }) {
					t.Fatalf("seed %d, step %d: %s was said to be missing, the file says %s", seed, step, n.Key, s)
				}
			}
			again.advance(c.e.Now())
			if a, b := state(c.e)+fmt.Sprint(c.told), state(again.e)+fmt.Sprint(again.told); a != b {
				t.Fatalf("seed %d, step %d: the file does not say what the memory does\n%s\n%s", seed, step, a, b)
			}
		}
		if len(told) == 0 && pace > second {
			t.Errorf("seed %d: nothing ever happened", seed)
		}
	}
}

func TestOpenAgain(t *testing.T) {
	fs := memory{}
	c, err := openCore(fs, "db", at(start))
	if err != nil || len(c.notes) != 1 || c.notes[0] != "db is new, it knows no keys yet" {
		t.Fatalf("%q %v", c.notes, err)
	}
	for i := range int64(20) {
		c.do(recSeen, start+i*minute, []int64{start + i*minute}, "a")
	}
	if err := c.close(); err != nil {
		t.Fatal(err)
	}
	fs["db"].b = append(fs["db"].b, "the beginning of a record"...)
	c, err = openCore(fs, "db", at(start+100*minute))
	want := []string{"the last 25 bytes of db make no sense, probably because a write was interrupted: they are gone", "nobody was listening from 2026-01-05T00:19:00Z to 2026-01-05T01:40:00Z"}
	if err != nil || !slices.Equal(c.notes, want) {
		t.Fatalf("%q %v", c.notes, err)
	}
	if s, _ := c.e.Status("a"); s != engine.Unknown {
		t.Errorf("a is %s", s)
	}
	c.close()
	if _, err := openCore(fs, "db", at(start-day)); err == nil || !strings.Contains(err.Error(), "the system clock says 2026-01-04T00:00:00Z, but the last record of db was written at 2026-01-05T01:40:00Z: one of the two is wrong. If it is the record, start from a backup, or wait until 2026-01-05T00:40:00Z") {
		t.Errorf("a clock that went back by a day: %v", err)
	}
	if c, err = openCore(fs, "db", at(start+99*minute)); err != nil || c.e.Now() != start+100*minute {
		t.Errorf("a clock that went back by a minute: %v", err)
	}
}

func TestDeletedFile(t *testing.T) {
	const note = "db had been deleted, it has been written again"
	for _, how := range []string{"tick", "commit", "close"} {
		fs := memory{}
		c, _ := openCore(fs, "db", at(start))
		c.notes = nil
		c.do(recSeen, start, []int64{start}, "a")
		c.commit()
		delete(fs, "db")
		c.do(recSeen, start, []int64{start}, "b")
		var err error
		switch how {
		case "tick":
			err = c.tick()
		case "commit":
			_, err = c.commit()
		case "close":
			err = c.close()
		}
		if err != nil || !slices.Equal(c.notes, []string{note}) {
			t.Fatalf("%s: %q %v", how, c.notes, err)
		}
		again, err := openCore(fs, "db", at(start))
		if err != nil || again.e.Len() != 2 {
			t.Fatalf("%s: %v", how, err)
		}
		fs["db"].b = fs["db"].b[:20]
		if again.tick() == nil {
			t.Errorf("%s: somebody else's file was written to", how)
		}
	}
}

// TestCompact: a long log is replaced by a snapshot, but never a file that somebody else has put there.
func TestCompact(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		b := newBench(t, Config{})
		b.s.core.minLog = 1000
		for i := range 300 {
			b.now = b.now.Add(time.Second)
			b.s.requests <- request{from: b.c, at: b.s.pulse.beat(), args: []string{"SEEN", fmt.Sprintf("a:%d", i%3)}}
			if b.s.nextTick = b.s.core.e.Now() + minute; b.s.settle() != nil {
				t.Fatal("it does not work at all")
			}
		}
		if log := b.s.core.s.Log(); log < 5000 {
			t.Fatalf("the log has only %d bytes", log)
		}
		if replaced {
			b.fs["db"] = &memFile{b: []byte("a precious backup")}
		}
		b.s.nextTick = 0
		err := b.s.settle()
		if replaced && (err == nil || string(b.fs["db"].b) != "a precious backup") {
			t.Errorf("the backup is gone: %v, %q", err, b.fs["db"].b[:8])
		}
		if !replaced && (err != nil || b.s.core.s.Log() != 0) {
			t.Errorf("not compacted: %v, %d bytes", err, b.s.core.s.Log())
		}
	}
}

// TestLongNames: a record must never be longer than what can be read back.
func TestLongNames(t *testing.T) {
	b := newBench(t, Config{})
	b.ask("SEEN before")
	long := []string{"DEL"}
	for range 20 {
		long = append(long, strings.Repeat("x", 60000))
	}
	b.s.requests <- request{from: b.c, at: b.s.pulse.beat(), args: append(long, "before")}
	b.settle()
	if got := b.heard(b.c); got != "1" {
		t.Errorf("got %s", got)
	}
	b.expect("SEEN after", "1")
	b.restart(Config{Path: "db", clock: b.s.cfg.clock})
	b.expect("KEYS", "[after]")
}

// TestClockBehindTheFile: a machine without a clock of its own starts twenty minutes ago.
func TestClockBehindTheFile(t *testing.T) {
	b := newBench(t, Config{})
	b.wait(40 * time.Minute)
	b.ask("SEEN other")
	b.s.core.close()
	b.now = b.now.Add(-20 * time.Minute)
	b.restart(Config{Path: "db", clock: b.s.cfg.clock})
	if !strings.Contains(b.ask("INFO"), "clock_behind_ms:1200000") {
		t.Error("INFO does not say that the clock is behind")
	}
	b.expect("EXPECT job WITHIN 10m", "2026-01-05T00:50:00Z")
	b.now = b.now.Add(5 * time.Second)
	b.expect("SEEN job", "1")
	b.wait(time.Hour)
	b.expect("MISSING", "[]")
}

// FuzzApply: a file whose checksums are right may still contain nonsense. It is refused, or it makes sense enough to work with.
func FuzzApply(f *testing.F) {
	e := engine.New()
	for i := range int64(12) {
		e.Advance(start + i*day)
		e.Seen("a:1", start+i*day)
		e.Seen("a:2", start+i*day)
	}
	e.ExpectBy("b", start+20*day)
	e.Advance(start + 13*day)
	var saved [][]byte // the engine, then the group a, then its keys, then the others
	e.Save(func(b []byte) { saved = append(saved, bytes.Clone(b)); f.Add(byte(recState), bytes.Clone(b)) })
	f.Add(byte(recSeen), record(recSeen, start, []int64{start}, "a:1", "x").Body)
	f.Add(byte(recEvery), record(recEvery, start, []int64{day, hour}, "a:1").Body)
	f.Add(byte(recBlind), record(recBlind, start, nil).Body)
	f.Fuzz(func(t *testing.T, kind byte, body []byte) {
		c := newCore(nil, "")
		for _, b := range saved[:2] {
			if err := c.e.Load(b); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.apply(store.Record{Kind: kind, Body: body}); err != nil {
			return
		}
		now := c.e.Now()
		if now > start+1000*day {
			return
		}
		c.e.Advance(now + day)
		c.e.Seen("a:1", now+day)
		c.e.Blind(now + 2*day)
		c.e.Why("a:1")
		c.e.Delete("a:1")
		c.e.Advance(now + 400*day)
	})
}
