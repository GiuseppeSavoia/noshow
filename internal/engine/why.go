package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/when"
)

// Clock writes a moment as noshow always writes it, in a form that it can also read.
func Clock(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05Z") }

func dur(ms int64) string { return when.Short(time.Duration(ms) * time.Millisecond) }

// pace writes a gap as people say it: a job that comes every 23h 59m 12s, more or less, comes every day.
func pace(ms int64) string {
	for _, unit := range []int64{day, hour, minute, second} {
		if n := (ms + unit/2) / unit; n > 0 && max(ms-n*unit, n*unit-ms) <= ms/50 {
			return dur(n * unit)
		}
	}
	return dur(ms)
}

func ago(ms int64) string {
	if ms < second {
		return "just now"
	}
	return dur(ms) + " ago"
}

// Why explains the status of a key, in a few sentences. The first word of the first one is the status itself.
func (e *Engine) Why(name string) []string {
	k := e.keys[name]
	if k == nil {
		return nil
	}
	due := k.expected()
	limit, _ := k.limit()
	var first string
	switch s := e.status(k); s {
	case Missing:
		first = fmt.Sprintf("missing since %s, for %s", Clock(k.missing), dur(e.now-k.missing))
	case Learning:
		turns := int64(len(k.turns))
		switch {
		case turns > firstGaps && k.last-k.born < minAge:
			first = "learning: it has been known for less than a minute"
		case turns > firstGaps:
			first = "learning: too many of its arrivals may have been lost while noshow was not listening"
		case turns < k.count:
			first = fmt.Sprintf("learning: %s so far on %s, its silence means something after %d", plural(k.count, "arrival"), plural(turns, "occasion"), firstGaps+1)
		default:
			first = fmt.Sprintf("learning: %s so far, its silence means something after %d", plural(k.count, "arrival"), firstGaps+1)
		}
	case Unknown:
		d := e.deaf[len(e.deaf)-1]
		for _, x := range e.deaf { // the longest since it came last
			if x.to > k.last && (d.to <= k.last || x.to-x.from > d.to-d.from) {
				d = x
			}
		}
		first = fmt.Sprintf("unknown: noshow was not listening from %s to %s, so an arrival may have been lost", Clock(d.from), Clock(d.to))
	case Late:
		first = fmt.Sprintf("late: it was expected by %s, %s; missing after %s", Clock(due), ago(e.now-due), Clock(limit))
	default:
		first = fmt.Sprintf("ok: expected by %s, in %s; missing after %s", Clock(due), dur(due-e.now), Clock(limit))
		if k.once != 0 {
			first = fmt.Sprintf("ok: it has until %s, %s from now", Clock(k.once), dur(k.once-e.now))
		} else if due <= e.now { // irregular, and not silent for long enough to be called late
			first = fmt.Sprintf("ok: silent for %s, missing after %s", dur(e.now-k.last), Clock(limit))
		}
	}
	out := []string{first}
	if k.count == 0 {
		out = append(out, "never seen")
	} else {
		out = append(out, fmt.Sprintf("last seen %s, %s; %s in all", Clock(k.last), ago(e.now-k.last), plural(k.count, "arrival")))
	}
	out = append(out, k.habits()...)
	if k.in != nil && len(k.in.keys) > 1 {
		i := e.incident(k.group, k.in)
		out = append(out, "it is one of "+i.who()+i.when())
	}
	return out
}

// habits says what the expectation is based on, and where its patience comes from.
func (k *key) habits() []string {
	why := k.why
	if k.missing == 0 {
		_, why = k.limit()
	}
	switch why {
	case byDate:
		return []string{fmt.Sprintf("set by hand: EXPECT %s BY %s", k.name, Clock(k.once))}
	case byHand:
		return []string{fmt.Sprintf("set by hand: EXPECT %s EVERY %s GRACE %s", k.name, compact(k.every), compact(k.grace))}
	case byRoll:
		came, rounds := k.attendance()
		return []string{fmt.Sprintf("it has no rhythm of its own, but it came to %d of the last %d rounds of %s before this one", came, rounds, pattern(k.group.name)),
			fmt.Sprintf("the roll was called at %s and it was not there", Clock(k.missing))}
	}
	c := k.conduct()
	switch k.mood {
	case moodLearning:
		return nil
	case moodRegular:
		rhythm := fmt.Sprintf("it comes every %s: on time %d times out of the last %d", pace(k.gap), c.onTime, c.gaps)
		if k.slot > 0 {
			rhythm += ", and it usually pauses here"
		}
		return []string{rhythm, fmt.Sprintf("patience: %s, %s", dur(k.patience), k.whyPatience(c))}
	}
	what := "it has no clear rhythm"
	if k.mood == moodYoung {
		what = "it is too new to have a rhythm"
	}
	gaps := fmt.Sprintf("its last %d gaps go from %s to %s", c.gaps, dur(c.shortest), dur(c.longest))
	if c.pauses > 0 {
		gaps += ", usual pauses excluded"
	}
	return []string{what + ": " + gaps,
		fmt.Sprintf("patience: about %s of silence, because its longest was %s", dur(k.deadline()-k.base()), dur(c.longest))}
}

func (k *key) whyPatience(c conduct) string {
	switch p := k.patience; {
	case c.gaps < enoughSlow || c.gaps < enough && k.gap < week:
		return "a lot, because this rhythm is new"
	case c.gaps < enough:
		return "doubled, because this rhythm has been seen only a few times"
	case c.hiccups > 0:
		return fmt.Sprintf("doubled for each of the %d times it came back by itself in the last week", c.hiccups)
	case p == k.gap && p > clockSlack:
		return "a whole gap, the most it can be"
	case p == c.worst*3/2:
		return fmt.Sprintf("one and a half times its worst recent delay, %s", dur(c.worst))
	case p == clockSlack:
		return "because clocks change by an hour twice a year"
	case p == 2*k.gap:
		return "two gaps"
	}
	return "a tenth of the gap"
}

func compact(ms int64) string { return when.Compact(time.Duration(ms) * time.Millisecond) }

func pattern(group string) string {
	if group == "" {
		return "the keys without a group"
	}
	return group + ":*"
}

func plural(n int64, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func (i Incident) who() string {
	n := len(i.Missing)
	s := fmt.Sprintf("%d of the %d keys of %s", n, i.Size, pattern(i.Group))
	if n == i.Size && n > 1 {
		s = fmt.Sprintf("all the %d keys of %s", n, pattern(i.Group))
	}
	if len(i.Late) > 0 {
		s += fmt.Sprintf(" (and %d more are late)", len(i.Late))
	}
	return s
}

// Describe says in one line who is missing, and what is known about it.
func (e *Engine) Describe(i Incident) string {
	if len(i.Missing) == 1 {
		k := e.keys[i.Missing[0]]
		s := k.name + ", never seen"
		if k.count > 0 {
			s = k.name + ", last seen " + Clock(k.last)
			if k.why == byRhythm && k.mood == moodRegular {
				s += ", it comes every " + pace(k.gap)
			}
		}
		if len(i.Late) > 0 {
			s += fmt.Sprintf(" (and %d more of %s are late)", len(i.Late), pattern(i.Group))
		}
		return s
	}
	return i.who() + i.when() + ": " + Some(i.Missing)
}

// when says when all of them went silent, unless some have never been seen.
func (i Incident) when() string {
	if i.From == 0 || i.To < i.From {
		return ""
	}
	return fmt.Sprintf(", silent since between %s and %s", Clock(i.From), Clock(i.To))
}

// Some names the first few of a list, and counts the others.
func Some(names []string) string {
	const shown = 3
	if len(names) <= shown+1 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:shown], ", "), len(names)-shown)
}

// Summary counts the keys that match by status, in one line.
func (e *Engine) Summary(match func(string) bool) string {
	n, by := e.Count(match)
	var parts []string
	for _, s := range Statuses {
		if by[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", by[s], s))
		}
	}
	if n == 0 {
		return "0 keys"
	}
	return plural(int64(n), "key") + ": " + strings.Join(parts, ", ")
}
