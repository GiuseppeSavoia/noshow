// Package server is noshow as others see it: a port that speaks the Redis protocol, in front of the engine and its file.
package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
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
	notes  []string       // for people

	minLog int64 // the length of a log that is not worth compacting

	told map[string]int64 // the keys that the other side of the webhook believes to be missing, and the incident in which they were told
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
	recTold   = 'w' // the webhook has told that they are missing: incident, keys
	recUntold = 'u' // and that they no longer are: keys
)

const (
	slack     = time.Hour
	namesEach = 1000 // names in one record, at most
)

// openCore reads the file, if there is one, and puts a fresh one in its place. Between the last record and the present, nobody was listening.
func openCore(fs store.FS, path string, clock func() int64) (c *core, err error) {
	c = newCore(fs, path)
	torn, err := store.Load(fs, path, func(r store.Record) error { _, err := c.apply(r); return err })
	now := clock() // reading may have taken a while
	switch last := c.e.Now(); {
	case errors.Is(err, os.ErrNotExist):
		c.e.Advance(now)
		c.note("%s is new, it knows no keys yet", path)
	case err != nil:
		return nil, err
	case last > now+slack.Milliseconds():
		return nil, fmt.Errorf("the system clock says %s, but the last record of %s was written at %s: one of the two is wrong. If it is the record, "+
			"start from a backup, or wait until %s", engine.Clock(now), path, engine.Clock(last), engine.Clock(last-slack.Milliseconds()))
	default:
		if torn > 0 {
			c.note("the last %d bytes of %s make no sense, probably because a write was interrupted: they are gone", torn, path)
		}
		if last > 0 && now > last {
			c.note("nobody was listening from %s to %s", engine.Clock(last), engine.Clock(now))
		}
		c.e.Blind(now)
	}
	c.s, err = store.Create(fs, path, c.snapshot)
	if err != nil {
		return nil, err
	}
	c.logged = c.e.Now()
	c.e.OnEvent = func(ev engine.Event) { c.news = append(c.news, ev) }
	return c, nil
}

func (c *core) note(format string, a ...any) { c.notes = append(c.notes, fmt.Sprintf(format, a...)) }

func newCore(fs store.FS, path string) *core {
	return &core{fs: fs, path: path, e: engine.New(), minLog: 64 << 20, told: map[string]int64{}}
}

func (c *core) snapshot(emit func(store.Record)) {
	c.e.Save(func(b []byte) { emit(store.Record{Kind: recState, Body: b}) })
	for id, keys := range byIncident(c.told) {
		for some := range slices.Chunk(keys, namesEach) {
			emit(record(recTold, c.e.Now(), []int64{id}, some...))
		}
	}
}

func byIncident(told map[string]int64) map[int64][]string {
	out := map[int64][]string{}
	for k, id := range told {
		out[id] = append(out[id], k)
	}
	return out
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
		if size <= 0 || x < 0 {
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
	case recTold:
		id := number()
		names(func(key string) bool { c.told[key] = id; return true })
	case recUntold:
		names(func(key string) bool { delete(c.told, key); return true })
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
	if err := c.save(); err != nil {
		return nil, err
	}
	news := c.news
	c.news = nil
	return news, nil
}

func (c *core) save() error {
	err := c.s.Commit()
	if errors.Is(err, os.ErrNotExist) { // everything that the file said is also in memory
		c.note("%s had been deleted, it has been written again", c.path)
		err = c.s.Rewrite(c.snapshot)
	}
	if err != nil {
		return fmt.Errorf("cannot write: %w", err)
	}
	return nil
}

// tick is done now and then: it writes down that somebody was still listening, and that everything up to here is safe.
func (c *core) tick() error {
	c.do(recTick, c.e.Now(), nil)
	c.s.Vouch()
	return c.save()
}

// compact makes the file shorter if the log has become long. It must not be called when commit has failed: it would put our file in the place
// of one that somebody has just restored.
func (c *core) compact() error {
	if c.s.Log() <= max(c.minLog, 2*c.s.Snapshot()) {
		return nil
	}
	if err := c.s.Rewrite(c.snapshot); err != nil {
		return fmt.Errorf("cannot rewrite: %w", err)
	}
	return nil
}

// close leaves everything on disk.
func (c *core) close() error { return errors.Join(c.tick(), c.s.Close()) }
