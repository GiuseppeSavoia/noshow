package engine

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
)

// A Status is what noshow thinks of a key, in one word.
type Status string

const (
	Learning Status = "learning" // too few arrivals for its silence to mean anything
	OK       Status = "ok"       // it came, or it is not expected yet
	Late     Status = "late"     // overdue, but by no more than is normal for it
	Missing  Status = "missing"  // it should be here and isn't
	Unknown  Status = "unknown"  // it may have come while nobody was listening
)

// Statuses in the order in which they are counted for people.
var Statuses = []Status{OK, Late, Missing, Unknown, Learning}

func (e *Engine) status(k *key) Status {
	switch {
	case k.missing != 0:
		return Missing
	case k.once != 0:
		return OK
	case k.unsure:
		return Unknown
	case k.lateAt(e.now):
		if k.inDoubt() {
			return Unknown
		}
		return Late
	case k.every == 0 && k.mood == moodLearning:
		return Learning
	}
	return OK
}

// inDoubt: nobody was listening for part of the time in which the arrival could have come.
func (k *key) inDoubt() bool {
	if k.every != 0 {
		start := k.dueByHand() - k.every
		return k.mute.reasonable(start, start+k.every+k.grace)
	}
	return k.mood == moodRegular && k.doubt.reasonable(k.window())
}

// Status returns the status of a key at the present of the engine.
func (e *Engine) Status(name string) (Status, bool) {
	k := e.keys[name]
	if k == nil {
		return "", false
	}
	return e.status(k), true
}

// Len is the number of keys, Arrivals that of the arrivals ever recorded.
func (e *Engine) Len() int        { return len(e.keys) }
func (e *Engine) Arrivals() int64 { return e.arrivals }

// Count returns how many keys have each status.
func (e *Engine) Count(match func(string) bool) (n int, by map[Status]int) {
	by = map[Status]int{}
	for name, k := range e.keys {
		if match(name) {
			n++
			by[e.status(k)]++
		}
	}
	return n, by
}

// Keys returns the names that match, sorted.
func (e *Engine) Keys(match func(string) bool) []string {
	list := []string{}
	for name := range e.keys {
		if match(name) {
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return list
}

// Missing returns the names of the missing keys that match: the latest absence first, then by name.
func (e *Engine) Missing(match func(string) bool) []string {
	var list []*key
	for name, k := range e.keys {
		if k.missing != 0 && match(name) {
			list = append(list, k)
		}
	}
	slices.SortFunc(list, func(a, b *key) int { return cmp.Or(cmp.Compare(b.missing, a.missing), strings.Compare(a.name, b.name)) })
	names := make([]string, len(list))
	for i, k := range list {
		names[i] = k.name
	}
	return names
}

// Expected says when the next arrival of a key is due, which is in the past if it is overdue. known is false if there is no such key; the
// time is 0 if nothing is expected.
func (e *Engine) Expected(name string) (at int64, known bool) {
	k := e.keys[name]
	if k == nil {
		return 0, false
	}
	return k.expected(), true
}

// Limit is the moment after which the key will be missing, or since when it is; 0 if there is none.
func (e *Engine) Limit(name string) int64 {
	k := e.keys[name]
	if k == nil {
		return 0
	}
	if k.missing != 0 {
		return k.missing
	}
	limit, _ := k.limit()
	return limit
}

// LastBlind returns the last time during which nobody was listening; zeros if there was none.
func (e *Engine) LastBlind() (from, to int64) {
	if n := len(e.deaf); n > 0 {
		return e.deaf[n-1].from, e.deaf[n-1].to
	}
	return 0, 0
}

// A Date is an entry of the timetable.
type Date struct {
	At  int64
	Key string
}

// Timetable returns the next n arrivals expected from now on, soonest first.
func (e *Engine) Timetable(n int) []Date {
	var list []Date
	for name, k := range e.keys {
		if at := k.expected(); at >= e.now && k.missing == 0 {
			list = append(list, Date{at, name})
		}
	}
	slices.SortFunc(list, func(a, b Date) int { return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.Key, b.Key)) })
	return list[:min(n, len(list))]
}

// Idle returns the keys from which nothing is expected and which have not come since the given moment.
func (e *Engine) Idle(since int64) []string {
	var list []string
	for name, k := range e.keys {
		if limit, _ := k.limit(); limit == 0 && k.missing == 0 && k.last < since {
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return list
}

// An Incident is a group of keys that went silent together, or a single one.
type Incident struct {
	ID            int64
	Group         string // the name of the keys up to the last colon
	Size          int    // how many keys the group has
	Since         int64  // when the first of them was found missing
	From, To      int64  // all of them went silent between these two moments
	Missing, Late []string
}

func (e *Engine) incident(g *group, i *incident) Incident {
	out := Incident{ID: i.id, Group: g.name, Size: len(g.keys), Since: i.opened, To: math.MaxInt64}
	for k := range i.keys {
		out.From = max(out.From, k.last)
		if due := k.expected(); due > k.last {
			out.To = min(out.To, due)
		}
		if k.missing != 0 {
			out.Missing = append(out.Missing, k.name)
		} else {
			out.Late = append(out.Late, k.name)
		}
	}
	slices.Sort(out.Missing)
	slices.Sort(out.Late)
	return out
}

// IncidentOf returns the open incident to which a key belongs, if any.
func (e *Engine) IncidentOf(name string) (Incident, bool) {
	if k := e.keys[name]; k != nil && k.in != nil {
		return e.incident(k.group, k.in), true
	}
	return Incident{}, false
}

// Incidents returns the open incidents, the latest first.
func (e *Engine) Incidents() []Incident {
	var list []Incident
	for _, name := range slices.Sorted(maps.Keys(e.groups)) {
		g := e.groups[name]
		for _, i := range g.open {
			list = append(list, e.incident(g, i))
		}
	}
	slices.SortFunc(list, func(a, b Incident) int { return cmp.Or(cmp.Compare(b.Since, a.Since), cmp.Compare(b.ID, a.ID)) })
	return list
}
