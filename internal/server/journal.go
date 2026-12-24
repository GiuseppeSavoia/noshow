package server

import (
	"fmt"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/when"
)

// Journal tells people what happens, in lines. Keys that go missing together share a line: a bad day must not take 640 of them.
type Journal struct {
	e     *engine.Engine
	print func(at int64, line string)
	open  map[int64]*absence // by incident
	total int
}

type absence struct {
	since, last int64
	size        int // keys that are missing now
	most        int // and at the worst moment
	told        int // how many there were when the last line was written
	who         string
}

// NewJournal returns a journal of what happens to e from now on.
func NewJournal(e *engine.Engine, print func(at int64, line string)) *Journal {
	return &Journal{e: e, print: print, open: map[int64]*absence{}}
}

// Absences counts those that were told, and Open those that are not over.
func (j *Journal) Absences() int { return j.total }
func (j *Journal) Open() int     { return len(j.open) }

// Note writes about these events, which must be the latest news of the engine.
func (j *Journal) Note(news []engine.Event) {
	for _, ev := range news {
		a := j.open[ev.Incident]
		if ev.Missing {
			if a == nil {
				a = &absence{since: ev.At}
				j.open[ev.Incident] = a
				j.total++
			}
			a.size++
			a.most = max(a.most, a.size)
			a.last = ev.At
			continue
		}
		if a == nil { // it was missing before the journal was opened
			a = &absence{since: ev.At - ev.Late, size: 1, most: 1}
		}
		a.size--
		if a.size > 0 {
			continue
		}
		delete(j.open, ev.Incident)
		if a.told == 0 && a.last != 0 {
			continue // it went and came back between two lines
		}
		switch {
		case a.most > 1:
			j.print(ev.At, fmt.Sprintf("back: all the %d keys that were missing with %s, after %s", a.most, a.who, short(ev.At-a.since)))
		case ev.Late > 0:
			j.print(ev.At, fmt.Sprintf("back: %s, %s late", ev.Key, short(ev.Late)))
		default:
			j.print(ev.At, fmt.Sprintf("no longer expected: %s", ev.Key))
		}
	}
	for _, ev := range news {
		a := j.open[ev.Incident]
		if !ev.Missing || a == nil || a.size < 2*a.told || a.size == a.told {
			continue
		}
		if i, ok := j.e.IncidentOf(ev.Key); ok && i.ID == ev.Incident {
			if a.told == 0 {
				a.who = ev.Key
			}
			a.told = a.size
			j.print(a.last, "missing: "+j.e.Describe(i))
		}
	}
}

func short(ms int64) string { return when.Short(time.Duration(ms) * time.Millisecond) }
