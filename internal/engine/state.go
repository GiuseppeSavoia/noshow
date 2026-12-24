package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// The state is saved as a list of records: one for the engine, then for every group one for the group itself, one for each of its open
// incidents and one for each of its keys. Numbers are varints. What is derived is saved too, so that what is read back is exactly what was
// there, and not what a newer version of the rules would make of it.
const (
	recEngine   = 'e'
	recGroup    = 'g'
	recIncident = 'i'
	recKey      = 'k'

	stateVersion = 1
)

// Save hands the whole state to emit, one record at a time. The records are the same for the same state. emit must not keep them.
func (e *Engine) Save(emit func(record []byte)) {
	w := &writer{}
	w.start(recEngine)
	w.ints(stateVersion, e.now, e.lastID, e.arrivals, int64(len(e.deaf)))
	for _, s := range e.deaf {
		w.ints(s.from, s.to)
	}
	emit(w.b)
	for _, name := range slices.Sorted(maps.Keys(e.groups)) {
		g := e.groups[name]
		w.start(recGroup)
		w.text(name)
		w.ints(g.hold, int64(g.round), int64(g.came), g.first, g.early, g.half, g.doors)
		w.list(g.usual)
		w.list(g.paces)
		w.list(g.halves)
		emit(w.b)
		for _, i := range g.open {
			w.start(recIncident)
			w.ints(i.id, i.opened)
			emit(w.b)
		}
		for _, k := range g.keys {
			w.start(recKey)
			w.text(k.name)
			w.key(k)
			emit(w.b)
		}
	}
}

func (w *writer) key(k *key) {
	in := int64(0)
	if k.in != nil {
		in = k.in.id
	}
	w.ints(k.count, k.hold, k.missing, int64(k.why), in, bit(k.unsure), k.every, k.grace, k.from, k.mute.deaf, int64(k.mute.heard), k.muted, k.once, k.asked)
	w.ints(int64(k.round), int64(k.record), int64(k.known), int64(k.streak))
	w.ints(k.last, k.born, k.run, int64(k.runLen), k.sheetAt, bit(k.steady), k.assumed, int64(k.skipped), k.doubt.deaf, int64(k.doubt.heard))
	w.ints(int64(k.mood), k.gap, k.due, k.slot, k.patience, int64(len(k.turns)))
	for _, t := range k.turns {
		w.ints(t.at, t.late)
	}
	w.list(k.hiccups)
	for _, x := range k.sheet {
		w.b = binary.LittleEndian.AppendUint64(w.b, x)
	}
}

// Load reads back one record of Save, in the same order, into an engine that has just been made.
func (e *Engine) Load(record []byte) error {
	if len(record) == 0 {
		return errors.New("empty record")
	}
	r := &reader{b: record[1:]}
	switch record[0] {
	case recEngine:
		if v := r.int(); v != stateVersion {
			return fmt.Errorf("the state was saved by another version of noshow (format %d, this one reads %d)", v, stateVersion)
		}
		if e.now != 0 || len(e.groups) > 0 {
			return errors.New("the state begins twice")
		}
		e.now, e.lastID, e.arrivals = r.int(), r.int(), r.int()
		for range r.size(maxDeaf) {
			e.deaf = append(e.deaf, span{r.int(), r.int()})
		}
		if !plausible(e.now, e.lastID, e.arrivals) {
			return errImpossible
		}
	case recGroup:
		g := &group{name: r.text(), hold: r.int(), round: uint32(r.int()), came: int(r.int()), first: r.int(), early: r.int(), half: r.int(), doors: r.int()}
		g.usual, g.paces, g.halves = r.list(9), r.list(9), r.list(9)
		if !plausible(g.hold, int64(g.came), g.first, g.early, g.half, g.doors) || !plausible(g.usual...) || !plausible(g.halves...) ||
			slices.ContainsFunc(g.paces, func(x int64) bool { return !plausible(abs(x)) }) || // news that comes late can make them negative
			e.groups[g.name] != nil {
			return errImpossible
		}
		g.timer.group = g
		e.groups[g.name] = g
		e.loading = g
		if g.doors != 0 {
			e.set(&g.timer, max(g.doors, g.hold))
		}
	case recIncident:
		if e.loading == nil {
			return errors.New("an incident without a group")
		}
		e.loading.open = append(e.loading.open, &incident{id: r.int(), opened: r.int(), keys: map[*key]bool{}})
	case recKey:
		g := e.loading
		if g == nil {
			return errors.New("a key without a group")
		}
		k := &key{name: r.text(), group: g}
		k.timer.key = k
		in := r.key(k)
		for _, i := range g.open {
			if i.id == in {
				k.in = i
				i.keys[k] = true
			}
		}
		if r.err == nil && !k.plausible() {
			return errImpossible
		}
		if r.err == nil && (e.keys[k.name] != nil || groupOf(k.name) != g.name || (k.in == nil) != (in == 0) || k.missing != 0 && k.in == nil) {
			return fmt.Errorf("key '%s' does not fit", k.name)
		}
		g.keys = append(g.keys, k)
		e.keys[k.name] = k
		e.schedule(k)
	default:
		return fmt.Errorf("unknown record '%c'", record[0])
	}
	if r.err == nil && len(r.b) > 0 {
		return errors.New("a record is longer than expected")
	}
	return r.err
}

var errImpossible = errors.New("a record has numbers that make no sense")

// plausible reports whether these can be moments, or lengths of time, or numbers of things. The checksum of a record says that it is what was
// written, and not that whoever wrote it was in their right mind.
func plausible(list ...int64) bool {
	for _, x := range list {
		if x < 0 || x > 1<<47 { // the year 6429
			return false
		}
	}
	return true
}

func (k *key) plausible() bool {
	for _, t := range k.turns {
		if !plausible(t.at) || t.late > 1<<47 || t.late < -1<<47 && t.late > afterHole {
			return false
		}
	}
	return plausible(k.hiccups...) && plausible(k.count, k.hold, k.missing, k.every, k.grace, k.from, k.mute.deaf, int64(k.mute.heard), k.muted, k.once, k.asked) &&
		plausible(k.last, k.born, k.run, int64(k.runLen), k.sheetAt, k.assumed, int64(k.skipped), k.doubt.deaf, int64(k.doubt.heard)) &&
		plausible(k.gap, k.due, k.slot, k.patience) && k.gap+k.due+k.patience >= 0 &&
		k.why >= byRhythm && k.why <= byDate && k.mood >= moodLearning && k.mood <= moodIrregular && (k.mood == moodLearning || len(k.turns) > 0) &&
		(k.count > 0) == (len(k.turns) > 0) && k.known >= 0 && k.known <= 64 && k.streak >= 0 && k.streak <= k.known
}

func (r *reader) key(k *key) (incident int64) {
	k.count, k.hold, k.missing, k.why, incident, k.unsure = r.int(), r.int(), r.int(), cause(r.int()), r.int(), r.int() == 1
	k.every, k.grace, k.from, k.mute.deaf, k.mute.heard, k.muted, k.once, k.asked = r.int(), r.int(), r.int(), r.int(), int(r.int()), r.int(), r.int(), r.int()
	k.round, k.record, k.known, k.streak = uint32(r.int()), uint64(r.int()), int(r.int()), int(r.int())
	k.last, k.born, k.run, k.runLen, k.sheetAt, k.steady = r.int(), r.int(), r.int(), int(r.int()), r.int(), r.int() == 1
	k.assumed, k.skipped, k.doubt.deaf, k.doubt.heard = r.int(), int(r.int()), r.int(), int(r.int())
	k.mood, k.gap, k.due, k.slot, k.patience = mood(r.int()), r.int(), r.int(), r.int(), r.int()
	for range r.size(maxTurns) {
		k.turns = append(k.turns, turn{r.int(), r.int()})
	}
	k.hiccups = r.list(maxHiccups)
	for i := range k.sheet {
		if len(r.b) < 8 {
			r.err = errShort
			return 0
		}
		k.sheet[i] = binary.LittleEndian.Uint64(r.b)
		r.b = r.b[8:]
	}
	return incident
}

type writer struct{ b []byte }

func (w *writer) start(kind byte) { w.b = append(w.b[:0], kind) }

func (w *writer) ints(list ...int64) {
	for _, x := range list {
		w.b = binary.AppendVarint(w.b, x)
	}
}

func (w *writer) list(list []int64) {
	w.ints(int64(len(list)))
	w.ints(list...)
}

func (w *writer) text(s string) {
	w.ints(int64(len(s)))
	w.b = append(w.b, s...)
}

func bit(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// reader stops at the first mistake: after that everything reads as zero.
type reader struct {
	b   []byte
	err error
}

var errShort = errors.New("a record is shorter than expected")

func (r *reader) int() int64 {
	x, n := binary.Varint(r.b)
	if n <= 0 || r.err != nil {
		r.err, r.b = errShort, nil
		return 0
	}
	r.b = r.b[n:]
	return x
}

func (r *reader) size(limit int) int {
	n := r.int()
	if n < 0 || n > int64(limit) {
		r.err, r.b = errors.New("a record has an impossible size"), nil
		return 0
	}
	return int(n)
}

func (r *reader) list(limit int) (list []int64) {
	for range r.size(limit) {
		list = append(list, r.int())
	}
	return list
}

func (r *reader) text() string {
	n := r.int()
	if n < 0 || n > int64(len(r.b)) {
		r.err, r.b = errShort, nil
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}
