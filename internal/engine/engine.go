// Package engine decides who should be here and isn't.
//
// It is a pure machine: no clock, no goroutines, no files. The caller says what happened and what time it is, always in the same order: first
// Advance to the present, then the news. Playing the same calls again gives the same state and the same events, which is how noshow gets its
// memory back after a restart.
package engine

import (
	"container/heap"
	"slices"
	"strings"
)

// Engine holds everything that noshow knows.
type Engine struct {
	// OnEvent, if set, is told when a key goes missing and when it no longer is. It must not call the engine.
	OnEvent func(Event)

	now      int64
	keys     map[string]*key
	groups   map[string]*group
	queue    queue
	lastID   int64 // of an incident
	arrivals int64
	deaf     []span // when nobody was listening, newest last
	loading  *group // the last one that Load has read
}

type span struct{ from, to int64 }

const maxDeaf = 64 // silences of our own that are remembered, to explain verdicts

// An Event is a change that somebody may want to hear about.
type Event struct {
	At       int64
	Key      string
	Missing  bool  // false: it is no longer missing, because it came or because somebody said so
	Came     bool  // it came
	Late     int64 // how long after it was due; not positive if it had come in time, and only the news was late
	Incident int64
}

type cause int8

const (
	byRhythm cause = iota // silent for longer than its own habits explain
	byRoll                // absent when its group came
	byHand                // silent for longer than EXPECT ... EVERY allows
	byDate                // did not come by the date of EXPECT ... WITHIN or BY
)

type key struct {
	rhythm
	name  string
	group *group
	count int64 // arrivals, ever
	timer timer
	hold  int64 // no verdict before this moment: it was reported with a delay, so there may be more to come

	missing int64 // since when; 0 = it is not
	why     cause
	in      *incident // the open incident it belongs to: it is missing, or was late when others went missing
	unsure  bool      // an arrival may have been lost while nobody was listening

	every, grace int64 // set by hand: missing when silent for longer than every+grace
	from         int64 // where that silence is counted from, if later than the last arrival
	mute         doubt // whether it may have come without being heard, for the expectation set by hand
	muted        int64 // when somebody started to listen again
	once         int64 // set by hand: it must come by this moment
	asked        int64 // when that was asked

	// Roll call, see roll.go.
	round  uint32
	record uint64
	known  int
	streak int
}

// New returns an empty engine.
func New() *Engine { return &Engine{keys: map[string]*key{}, groups: map[string]*group{}} }

// Now is the moment to which the engine has advanced.
func (e *Engine) Now() int64 { return e.now }

// ---- time ----

// A timer is something that becomes true by itself: a key goes missing, or the roll of a group is called.
type timer struct {
	at    int64
	pos   int // in the queue, plus one; 0 = not there
	key   *key
	group *group
}

type queue []*timer

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	a, b := q[i], q[j]
	switch {
	case a.at != b.at:
		return a.at < b.at
	case (a.group == nil) != (b.group == nil):
		return a.group != nil // the roll call first: those who come answer it, whatever their own clock says
	case a.group != nil:
		return a.group.name < b.group.name
	}
	return a.key.name < b.key.name
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i]; q[i].pos, q[j].pos = i+1, j+1 }
func (q *queue) Push(x any)   { t := x.(*timer); *q = append(*q, t); t.pos = len(*q) }
func (q *queue) Pop() any {
	old := *q
	t := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	t.pos = 0
	return t
}

// set moves a timer; 0 stops it.
func (e *Engine) set(t *timer, at int64) {
	switch {
	case at == t.at && (at == 0) == (t.pos == 0):
	case at == 0:
		heap.Remove(&e.queue, t.pos-1)
		t.at = 0
	case t.pos == 0:
		t.at = at
		heap.Push(&e.queue, t)
	default:
		t.at = at
		heap.Fix(&e.queue, t.pos-1)
	}
}

// Next returns the first moment at which Advance will have something to do, if any.
func (e *Engine) Next() (int64, bool) {
	if len(e.queue) == 0 {
		return 0, false
	}
	return e.queue[0].at + 1, true
}

// Advance lets time pass until now. Everything that becomes true in the meantime does so at its own moment, in order. Something expected by
// a certain moment is late one millisecond after it. Time does not go back.
func (e *Engine) Advance(now int64) {
	for len(e.queue) > 0 && e.queue[0].at < now {
		t := heap.Pop(&e.queue).(*timer)
		e.now = max(e.now, t.at)
		t.at = 0
		if t.group != nil {
			e.rollCall(t.group)
		} else {
			k := t.key
			limit, why := k.limit()
			if why == byRhythm && k.excused(limit) || why == byHand && k.excusedByHand() {
				k.unsure = true
				e.schedule(k)
				continue
			}
			e.goMissing(k, limit, why)
		}
	}
	e.now = max(e.now, now)
}

// limit is the last moment at which the key is not missing yet; 0 if nothing is expected from it.
func (k *key) limit() (int64, cause) {
	switch {
	case k.once != 0:
		return k.once, byDate
	case k.every != 0:
		return k.dueByHand() + k.grace, byHand
	case k.mood != moodLearning:
		return k.deadline(), byRhythm
	}
	return 0, 0
}

func (k *key) dueByHand() int64 { return max(k.last, k.from) + k.every }

// expected is when the next arrival is due; 0 if nobody knows.
func (k *key) expected() int64 {
	switch {
	case k.once != 0:
		return k.once
	case k.every != 0:
		return k.dueByHand()
	case k.mood != moodLearning:
		return k.due
	}
	return 0
}

func (e *Engine) schedule(k *key) {
	limit, _ := k.limit()
	if limit == 0 || k.missing != 0 {
		e.set(&k.timer, 0)
		return
	}
	e.set(&k.timer, max(limit, k.hold))
}

// ---- arrivals ----

// Seen records that the key came at the given moment, not later than now, and reports whether that was news: the arrivals of a key are told
// in the order in which they happened, and one that is not newer than the last is ignored.
func (e *Engine) Seen(name string, at int64) bool {
	k := e.keys[name]
	if k == nil {
		k = e.add(name)
	} else if k.count > 0 && at <= k.last {
		return false
	}
	if g := k.group; g.doors != 0 && at > g.doors { // only when the past is being told: otherwise the timer has already rung
		e.rollCall(g)
	}
	if k.once != 0 && at >= k.asked-minute {
		k.once = 0
	}
	if k.missing != 0 && (k.why != byDate || k.once == 0) {
		if k.why == byRhythm && at <= k.missing && e.now <= k.missing+clockSlack { // it had come in time, only the news was late
			k.hiccups = push(k.hiccups, e.now, maxHiccups)
		}
		e.tell(Event{At: at, Key: name, Came: true, Late: at - k.expectedWhenLost(), Incident: k.in.id})
		k.missing = 0
	}
	if k.in != nil && k.missing == 0 {
		e.leave(k)
	}
	k.unsure, k.mute, k.from = false, doubt{}, 0
	k.count++
	e.arrivals++
	if k.arrive(at) {
		e.present(k, at)
	}
	k.hold = e.now + min(e.now-at, minute)
	e.schedule(k)
	return true
}

// expectedWhenLost is when a missing key should have come.
func (k *key) expectedWhenLost() int64 {
	switch k.why {
	case byDate:
		return k.missing
	case byHand:
		return k.missing - k.grace
	case byRoll:
		return min(k.missing, max(k.due, k.last))
	}
	return k.due
}

func (e *Engine) add(name string) *key {
	k := &key{name: name}
	k.timer.key = k
	prefix := groupOf(name)
	g := e.groups[prefix]
	if g == nil {
		g = &group{name: prefix, round: 1}
		g.timer.group = g
		e.groups[prefix] = g
	}
	k.group = g
	i, _ := g.find(name)
	g.keys = slices.Insert(g.keys, i, k)
	e.keys[name] = k
	return k
}

func (g *group) find(name string) (int, bool) {
	return slices.BinarySearchFunc(g.keys, name, func(x *key, n string) int { return strings.Compare(x.name, n) })
}

// groupOf returns the name up to its last colon. Keys without one form a group of their own, with an empty name.
func groupOf(name string) string { return name[:max(0, strings.LastIndexByte(name, ':'))] }

// Delete forgets a key and reports whether it existed.
func (e *Engine) Delete(name string) bool {
	k := e.keys[name]
	if k == nil {
		return false
	}
	if k.missing != 0 {
		e.tell(Event{At: e.now, Key: name, Incident: k.in.id})
	}
	if k.in != nil {
		e.leave(k)
	}
	e.set(&k.timer, 0)
	delete(e.keys, name)
	g := k.group
	i, _ := g.find(name)
	g.keys = slices.Delete(g.keys, i, i+1)
	if len(g.keys) == 0 {
		e.set(&g.timer, 0)
		delete(e.groups, g.name)
	}
	return true
}

func (e *Engine) tell(ev Event) {
	if e.OnEvent != nil {
		e.OnEvent(ev)
	}
}

// ---- expectations set by hand ----

// ExpectEvery replaces what was learned about the key with a limit on its silence. The key is created if it does not exist, and then the
// silence is counted from now.
func (e *Engine) ExpectEvery(name string, every, grace int64) {
	k := e.keyFor(name)
	k.every, k.grace, k.mute = every, grace, doubt{}
	if k.count == 0 {
		k.from = e.now
	}
	e.reconsider(k)
}

// ExpectBy waits for one arrival, by the given moment. It comes before every other expectation until it is fulfilled.
func (e *Engine) ExpectBy(name string, by int64) {
	k := e.keyFor(name)
	k.once, k.asked = by, e.now
	e.reconsider(k)
}

// ExpectAuto drops what was set by hand and goes back to what was learned.
func (e *Engine) ExpectAuto(name string) {
	k := e.keyFor(name)
	k.every, k.grace, k.from, k.once = 0, 0, 0, 0
	e.reconsider(k)
}

func (e *Engine) keyFor(name string) *key {
	if k := e.keys[name]; k != nil {
		return k
	}
	return e.add(name)
}

// reconsider judges a key again after its expectation has changed.
func (e *Engine) reconsider(k *key) {
	k.unsure = false
	if k.missing != 0 {
		if limit, why := k.limit(); limit != 0 && limit < e.now { // still missing, for a new reason
			k.missing, k.why = limit, why
			return
		}
		e.tell(Event{At: e.now, Key: k.name, Incident: k.in.id})
		k.missing = 0
	}
	if k.in != nil {
		e.leave(k)
	}
	e.schedule(k)
}

// ---- silences of our own ----

// Blind says that nobody was listening between the present of the engine and the given moment, which becomes the present. Clients need some
// time to come back, too, so the silence is taken to last a little longer.
func (e *Engine) Blind(to int64) {
	from := e.now
	if to <= from {
		return
	}
	end := to + min(to-from, minute)
	e.deaf = push(e.deaf, span{from, to}, maxDeaf)
	for _, g := range e.groups { // a roll that was heard only in part is not called
		g.dismiss()
		e.set(&g.timer, 0)
	}
	for _, k := range e.keys {
		if k.missing == 0 && k.once != 0 { // there is no next turn to wait for, but those who can say that it came must have the time to do so
			k.hold = max(k.hold, end)
			e.schedule(k)
		}
		if k.missing != 0 || k.count == 0 && k.every == 0 {
			continue
		}
		if k.count > 0 && k.hush(from, end) && k.every == 0 {
			k.unsure = true
		}
		if k.every != 0 {
			start := k.dueByHand() - k.every
			k.mute.add(start, start+k.every+k.grace, from, end)
			k.muted = end
		}
		e.schedule(k)
	}
	e.now = to
}

// excusedByHand does for an expectation set by hand what excused does for a learned one. Here the arrival could have come at any time since
// the last, so it is assumed to have come as late as possible: when somebody started to listen again.
func (k *key) excusedByHand() bool {
	start := k.dueByHand() - k.every
	if !k.mute.excuse(start, start+k.every+k.grace) {
		return false
	}
	k.from = max(k.from, k.muted)
	return true
}

// ---- incidents ----

// An incident gathers the keys of one group that may have gone silent for the same reason: when it was opened, all of them were already
// silent. From the outside, a holiday and a dead feed look the same, so both are incidents.
type incident struct {
	id     int64
	opened int64
	keys   map[*key]bool
}

func (e *Engine) goMissing(k *key, since int64, why cause) {
	k.missing, k.why, k.unsure = since, why, false
	e.set(&k.timer, 0)
	if k.in == nil {
		e.assign(k, since)
	}
	e.tell(Event{At: since, Key: k.name, Missing: true, Incident: k.in.id})
}

func (e *Engine) assign(k *key, since int64) {
	for _, i := range k.group.open {
		if k.last < i.opened && i.opened <= since {
			i.join(k)
			return
		}
	}
	e.lastID++
	i := &incident{id: e.lastID, opened: since, keys: map[*key]bool{}}
	k.group.open = append(k.group.open, i)
	i.join(k)
	for _, x := range k.group.keys { // those who are late at that moment probably have the same reason
		if x.in == nil && x.lateAt(since) {
			i.join(x)
		}
	}
}

func (i *incident) join(k *key) {
	i.keys[k] = true
	k.in = i
}

func (e *Engine) leave(k *key) {
	i := k.in
	delete(i.keys, k)
	k.in = nil
	if len(i.keys) == 0 {
		k.group.open = slices.DeleteFunc(k.group.open, func(x *incident) bool { return x == i })
	}
}

// lateAt reports whether the key is overdue but not missing: past its time if it is regular, past half of its patience if it is not.
func (k *key) lateAt(t int64) bool {
	switch {
	case k.missing != 0 || k.once != 0:
		return false
	case k.every != 0:
		return t > k.dueByHand()
	case k.mood == moodRegular:
		return t > k.due
	}
	return k.mood != moodLearning && 2*(t-k.due) >= k.patience
}
