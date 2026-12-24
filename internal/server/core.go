// Package server is noshow as others see it: a port that speaks the Redis protocol, in front of the engine and its file.
package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/store"
)

// core is the engine and its memory on disk. Everything that changes the engine is a record: it is applied, and written to the file. After a
// restart the same records are applied again, by the same function, and give the same state.
//
// Letting time pass is not a record, because it does not matter in how many steps it passes. But when it makes a key go missing, that must be
// on disk before anybody is told; commit takes care of it.
type core struct {
	fs     store.FS
	path   string
	e      *engine.Engine
	s      *store.Store
	logged int64          // the time of the last record
	news   []engine.Event // what commit has not made public yet
}

// The kinds of records. Their bodies are numbers, as varints, the first of which is always the present; and then names.
const (
	recState  = 's' // a part of the state as it was when the file was made
	recTick   = 't'
	recBlind  = 'b' // nobody was listening until now
	recSeen   = 'a' // arrivals: at, keys
	recEvery  = 'e' // EXPECT: every, grace, key
	recBy     = 'o' // EXPECT: by, key
	recAuto   = 'x' // EXPECT ... AUTO: key
	recDelete = 'd' // keys
)

const (
	minLog    = 64 << 20 // a log shorter than this is never compacted
	slack     = time.Hour
	namesEach = 1000 // names in one record, at most
)

// openCore reads the file, if there is one, and puts a fresh one in its place. Between the last record and the present, nobody was listening.
func openCore(fs store.FS, path string, clock func() int64) (c *core, notes []string, err error) {
	c = &core{fs: fs, path: path, e: engine.New()}
	torn, err := store.Load(fs, path, func(r store.Record) error { _, err := c.apply(r); return err })
	now := clock() // reading may have taken a while
	switch last := c.e.Now(); {
	case errors.Is(err, os.ErrNotExist):
		c.e.Advance(now)
		notes = append(notes, fmt.Sprintf("%s is new, it knows no keys yet", path))
	case err != nil:
		return nil, nil, err
	case last > now+slack.Milliseconds():
		return nil, nil, fmt.Errorf("the system clock says %s, but %s was written at %s: one of the two is wrong", engine.Clock(now), path, engine.Clock(last))
	default:
		if torn > 0 {
			notes = append(notes, fmt.Sprintf("the last write was interrupted: %d bytes that nobody had been promised are gone", torn))
		}
		if last > 0 && now > last {
			notes = append(notes, fmt.Sprintf("nobody was listening from %s to %s", engine.Clock(last), engine.Clock(now)))
		}
		c.e.Blind(now)
	}
	c.s, err = store.Create(fs, path, c.snapshot)
	if err != nil {
		return nil, nil, err
	}
	c.logged = c.e.Now()
	c.e.OnEvent = func(ev engine.Event) { c.news = append(c.news, ev) }
	return c, notes, nil
}

func (c *core) snapshot(emit func(store.Record)) {
	c.e.Save(func(b []byte) { emit(store.Record{Kind: recState, Body: b}) })
}

func record(kind byte, now int64, numbers []int64, names ...string) store.Record {
	b := binary.AppendVarint(nil, now)
	for _, n := range numbers {
		b = binary.AppendVarint(b, n)
	}
	for _, name := range names {
		b = binary.AppendUvarint(b, uint64(len(name)))
		b = append(b, name...)
	}
	return store.Record{Kind: kind, Body: b}
}

var errRecord = errors.New("a record does not make sense")

// apply does what a record says. n is the number of keys for which it was news.
func (c *core) apply(r store.Record) (n int, err error) {
	if r.Kind == recState {
		return 0, c.e.Load(r.Body)
	}
	b := r.Body
	number := func() int64 {
		x, size := binary.Varint(b)
		if size <= 0 {
			b, err = nil, errRecord
			return 0
		}
		b = b[size:]
		return x
	}
	names := func(do func(string) bool) {
		for len(b) > 0 {
			size, w := binary.Uvarint(b)
			if w <= 0 || size > uint64(len(b)-w) {
				err = errRecord
				return
			}
			if do(string(b[w : w+int(size)])) {
				n++
			}
			b = b[w+int(size):]
		}
	}
	now := number()
	if r.Kind == recBlind {
		c.e.Blind(now)
	} else {
		c.e.Advance(now)
	}
	switch r.Kind {
	case recTick, recBlind:
	case recSeen:
		at := number()
		names(func(key string) bool { return c.e.Seen(key, at) })
	case recEvery:
		every, grace := number(), number()
		names(func(key string) bool { c.e.ExpectEvery(key, every, grace); return true })
	case recBy:
		by := number()
		names(func(key string) bool { c.e.ExpectBy(key, by); return true })
	case recAuto:
		names(func(key string) bool { c.e.ExpectAuto(key); return true })
	case recDelete:
		names(c.e.Delete)
	default:
		return 0, fmt.Errorf("a record of kind %d was written by another version of noshow", r.Kind)
	}
	if err == nil && len(b) > 0 {
		err = errRecord
	}
	c.e.Advance(c.e.Now()) // what the record has made true
	return n, err
}

// do applies a new record and prepares it for the file.
func (c *core) do(kind byte, now int64, numbers []int64, names ...string) (n int) {
	now = max(now, c.e.Now())
	for first := true; first || len(names) > 0; first = false {
		some := names[:min(len(names), namesEach)]
		names = names[len(some):]
		r := record(kind, now, numbers, some...)
		news, err := c.apply(r)
		if err != nil {
			panic(fmt.Sprintf("noshow has written a record that it cannot read: %v", err))
		}
		n += news
		c.s.Append(r)
	}
	c.logged = now
	return n
}

// advance lets time pass.
func (c *core) advance(now int64) { c.e.Advance(now) }

// blind says that nobody was listening between the two moments.
func (c *core) blind(from, to int64) {
	c.do(recTick, from, nil)
	if to > c.e.Now() {
		c.do(recBlind, to, nil)
	}
}

// commit returns when everything that has happened is safely on disk, and with it the news: it can be told now.
func (c *core) commit() ([]engine.Event, error) {
	if len(c.news) > 0 && c.e.Now() > c.logged {
		c.do(recTick, c.e.Now(), nil)
	}
	if err := c.s.Commit(); err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", c.path, err)
	}
	news := c.news
	c.news = nil
	return news, nil
}

// tick is done now and then: it writes down that somebody was still listening, and looks after the file.
func (c *core) tick() (note string, err error) {
	c.do(recTick, c.e.Now(), nil)
	c.s.Vouch()
	if err := c.s.Commit(); err != nil {
		return "", fmt.Errorf("cannot write %s: %w", c.path, err)
	}
	err = c.s.Check()
	if errors.Is(err, os.ErrNotExist) {
		note = c.path + " had been deleted, it has been written again"
	} else if err != nil {
		return "", err
	} else if c.s.Log() <= max(minLog, 2*c.s.Snapshot()) {
		return "", nil
	}
	return note, c.s.Rewrite(c.snapshot)
}

// close leaves everything on disk.
func (c *core) close() error {
	c.do(recTick, c.e.Now(), nil)
	c.s.Vouch()
	return errors.Join(c.s.Commit(), c.s.Close())
}
