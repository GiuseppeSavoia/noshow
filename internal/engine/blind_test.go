package engine

import (
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"
	"time"
)

// A life is a key together with everything that goes wrong around it. Arrivals that happen while noshow is down, or while clients have not yet
// found out that it is back, are never heard.
type life struct {
	times  []int64 // when it really came
	silent []span  // when noshow was not running, or asleep
	death  int64   // after this moment it never comes again; 0 = it lives
}

// live tells the engine what it could hear, and returns the alarms raised while the key was alive and well, and when its death was noticed.
func (l life) live(t *testing.T, e *Engine, end int64) (wrong []Event, noticed int64) {
	e.OnEvent = func(ev Event) {
		if !ev.Missing {
			return
		}
		if l.death != 0 && ev.At > l.death {
			if noticed == 0 {
				noticed = e.now
			}
			return
		}
		wrong = append(wrong, ev)
	}
	i := 0
	hear := func(until int64) {
		for ; i < len(l.times) && l.times[i] < until; i++ {
			e.Advance(l.times[i])
			e.Seen("key", l.times[i])
		}
		e.Advance(until)
	}
	for _, s := range l.silent {
		if s.from >= end {
			break
		}
		hear(s.from)
		e.Blind(s.to)
		for i < len(l.times) && l.times[i] < s.to {
			i++
		}
	}
	hear(end)
	return wrong, noticed
}

var healthy = []struct {
	name string
	gap  int64
	next func(t int64, r *rand.Rand) int64 // the next time after t, without the noise
}{
	{"every 10 s", 10 * second, func(t int64, _ *rand.Rand) int64 { return t + 10*second }},
	{"every 5 min", 5 * minute, func(t int64, _ *rand.Rand) int64 { return t + 5*minute }},
	{"every hour", hour, func(t int64, _ *rand.Rand) int64 { return t + hour }},
	{"every day", day, func(t int64, _ *rand.Rand) int64 { return t + day }},
	{"weekdays", day, func(t int64, _ *rand.Rand) int64 {
		for t += day; !workday(time.UnixMilli(t).UTC()); t += day {
		}
		return t
	}},
	{"every week", week, func(t int64, _ *rand.Rand) int64 { return t + week }},
	{"every hour in office hours", hour, func(t int64, _ *rand.Rand) int64 {
		for t += hour; !workday(time.UnixMilli(t).UTC()) || time.UnixMilli(t).UTC().Hour() < 9 || time.UnixMilli(t).UTC().Hour() > 17; t += hour {
		}
		return t
	}},
	{"every quarter", 91 * day, func(t int64, _ *rand.Rand) int64 { return time.UnixMilli(t).UTC().AddDate(0, 3, 0).UnixMilli() }},
}

func newLife(n int, r *rand.Rand, turns int) life {
	h := healthy[n]
	var l life
	t := monday + 9*hour + r.Int64N(hour)
	for range turns {
		l.times = append(l.times, t+r.Int64N(min(h.gap/50, 4*hour)+1))
		t = h.next(t, r)
	}
	return l
}

// outages: some restarts of a few seconds, some silences of up to six gaps.
func (l *life) outages(n int, gap int64, first int, r *rand.Rand) {
	for range n {
		i := first + r.IntN(len(l.times)-first-8)
		from := l.times[i] + r.Int64N(gap)
		length := 4*second + r.Int64N(max(1, min(6*gap, 60*day)))
		if r.IntN(3) == 0 {
			length = 4*second + r.Int64N(2*minute)
		}
		l.silent = append(l.silent, span{from, from + length})
	}
	// in order, and without overlaps
	for i := range l.silent {
		for j := i; j > 0 && l.silent[j].from < l.silent[j-1].from; j-- {
			l.silent[j], l.silent[j-1] = l.silent[j-1], l.silent[j]
		}
	}
	out := l.silent[:0]
	for _, s := range l.silent {
		if len(out) == 0 || s.from > out[len(out)-1].to {
			out = append(out, s)
		}
	}
	l.silent = out
}

// scale multiplies the number of simulated lives: SCALE=10 go test -v -run 'Outages|Death' gives the numbers in docs/rules.md.
func scale() uint64 {
	n, _ := strconv.ParseUint(os.Getenv("SCALE"), 10, 16)
	return max(1, n)
}

// Nobody is accused of a silence that was ours.
func TestOutagesOfOurOwnAccuseNobody(t *testing.T) {
	total, accused := 0, 0
	for n, h := range healthy {
		outages, wrong := 0, 0
		example := ""
		for seed := range 400 * scale() {
			r := rand.New(rand.NewPCG(seed, uint64(n)))
			l := newLife(n, r, 80)
			l.outages(1+r.IntN(5), h.gap, 24, r)
			before, _ := life{times: l.times}.live(t, New(), l.times[len(l.times)-1])
			bad, _ := l.live(t, New(), l.times[len(l.times)-1])
			outages += len(l.silent)
			if extra := len(bad) - len(before); extra > 0 {
				wrong += extra
				if example == "" {
					example = fmt.Sprintf("seed %d: accused at %s, silences %s", seed, Clock(bad[0].At), describe(l.silent))
				}
			}
		}
		t.Logf("%-28s %5d outages, %3d false accusations %s", h.name, outages, wrong, example)
		total += outages
		accused += wrong
	}
	t.Logf("in all: %d outages, %d false accusations", total, accused)
	if 1000*accused > 2*total {
		t.Errorf("%d false accusations in %d outages: more than 2 in 1000", accused, total)
	}
}

func describe(l []span) (s string) {
	for _, x := range l {
		s += fmt.Sprintf("[%s %s] ", Clock(x.from), dur(x.to-x.from))
	}
	return s
}

// And nobody dies unnoticed because of them: neither with random outages, nor when the machine sleeps every night or for most of the day, nor
// when it is restarted all the time.
func TestEveryDeathIsNoticed(t *testing.T) {
	deaths := 0
	for n, h := range healthy {
		for _, how := range []string{"random outages", "asleep every night", "awake from 9 to 18", "restarted every hour"} {
			var delays []float64
			unnoticed, heard := 0, 0
			for seed := range 60 * scale() {
				r := rand.New(rand.NewPCG(seed, 100+uint64(n)))
				l := newLife(n, r, 60)
				died := 30 + r.IntN(20)
				l.death = l.times[died]
				l.times = l.times[:died+1]
				end := l.death + 40*h.gap + 30*day
				switch how {
				case "random outages":
					l.outages(1+r.IntN(4), h.gap, 12, r)
				case "asleep every night":
					for at := l.times[0]/day*day + 23*hour; at < end; at += day {
						l.silent = append(l.silent, span{at, at + 8*hour})
					}
				case "awake from 9 to 18":
					for at := l.times[0]/day*day + 18*hour; at < end; at += day {
						l.silent = append(l.silent, span{at, at + 15*hour})
					}
				case "restarted every hour":
					for at := l.times[0] + r.Int64N(hour); at < end; at += hour {
						l.silent = append(l.silent, span{at, at + 4*second + r.Int64N(20*second)})
					}
				}
				if h.gap < hour && how != "random outages" && len(l.silent) > 400 {
					l.silent = l.silent[:400]
				}
				e := New()
				_, noticed := l.live(t, e, end)
				if k := e.keys["key"]; k == nil || k.count < 12 {
					continue // it always came while nobody was listening: there is nothing to notice
				}
				heard++
				if s, _ := e.Status("key"); noticed == 0 && s == Missing {
					delays = append(delays, 0) // it was on the list already
				} else if noticed == 0 {
					unnoticed++
				} else {
					delays = append(delays, float64(noticed-l.death)/float64(h.gap))
				}
			}
			t.Logf("%-28s %-22s %3d lives, %d unnoticed, noticed after %.1f gaps (median), %.1f (worst)", h.name, how, heard, unnoticed, quantile(delays, .5), quantile(delays, 1))
			if unnoticed > 0 {
				t.Errorf("%s, %s: %d deaths out of %d went unnoticed", h.name, how, unnoticed, heard)
			}
			deaths += heard
		}
	}
	t.Logf("in all: %d deaths", deaths)
}

// A backup is due at 03:00 and noshow is down from 02:00 to 04:00.
func TestDownWhenTheBackupIsDue(t *testing.T) {
	night := monday + 30*day
	for _, dead := range []bool{false, true} {
		e, events := record()
		play(e, every(monday+3*hour, night, day, "backup"), night+2*hour)
		e.Blind(night + 4*hour)
		if s, _ := e.Status("backup"); s != Unknown || len(*events) != 0 {
			t.Errorf("right after: %s, %v", s, *events)
		}
		e.Advance(night + 20*hour)
		if s, _ := e.Status("backup"); s != Unknown {
			t.Errorf("in the evening: %s", s)
		}
		if !dead {
			e.Advance(night + day + 3*hour)
			e.Seen("backup", night+day+3*hour)
			if s, _ := e.Status("backup"); s != OK || len(*events) != 0 {
				t.Errorf("the night after: %s, %v", s, *events)
			}
			continue
		}
		e.Advance(night + day + 6*hour)
		if s, _ := e.Status("backup"); s != Missing || (*events)[0].At != night+day+3*hour+day/10 {
			t.Errorf("dead, the night after: %s, %v", s, *events)
		}
	}
}

// A restart of thirty seconds in the afternoon has nothing to do with a backup that is due at three in the morning.
func TestShortRestartExcusesNothing(t *testing.T) {
	night := monday + 30*day
	e, _ := record()
	play(e, every(monday+3*hour, night, day, "backup"), night-10*hour)
	e.Blind(night - 10*hour + 30*second)
	e.Advance(night + 2*hour + 50*minute)
	e.Blind(night + 2*hour + 51*minute)
	if s, _ := e.Status("backup"); s != OK {
		t.Errorf("got %s", s)
	}
	e.Advance(night + 6*hour)
	if s, _ := e.Status("backup"); s != Missing {
		t.Errorf("got %s", s)
	}
}
