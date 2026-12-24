package engine

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// Everything in this file went wrong once, and was found by people who tried to break it.

// watch counts the alarms of one key and remembers the last.
type watch struct {
	*Engine
	alarms int
	last   int64
}

func newWatch() *watch {
	w := &watch{Engine: New()}
	w.OnEvent = func(ev Event) {
		if ev.Missing {
			w.alarms++
			w.last = ev.At
		}
	}
	return w
}

func (w *watch) seen(at int64) { w.Advance(at); w.Seen("key", at) }

// A machine that sleeps for most of the day hears a daily job every single day. It must learn it, and notice its death.
func TestMostlyAsleep(t *testing.T) {
	for _, sleep := range []int64{8, 11, 12, 13, 15, 16, 20} {
		for _, lived := range []int{5, 9, 30, 100} {
			w := newWatch()
			wakes := 10*hour - 30*minute
			for d := range int64(lived) + 400 {
				w.Blind(monday + d*day + wakes)
				if d < int64(lived) {
					w.seen(monday + d*day + 10*hour)
				}
				w.Advance(monday + d*day + wakes + (24-sleep)*hour)
			}
			died := monday + int64(lived-1)*day + 10*hour
			if late := w.last - died; w.last < died || late > 30*day || lived >= 9 && late > 3*day { // patience only runs while it is awake
				t.Errorf("asleep for %d hours a day, dead after %d arrivals: noticed after %s", sleep, lived, dur(late))
			}
		}
	}
}

func TestIrregularAndAsleep(t *testing.T) {
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 5))
		w := newWatch()
		next, died := int64(monday), int64(monday)
		for d := range int64(400) {
			night, morning := monday+d*day+22*hour, monday+d*day+30*hour
			for ; next < night && d < 100; next += around(r, 16*3600, 0.6) * second {
				w.seen(next)
				died = next
			}
			next = max(next, morning)
			w.Advance(night)
			w.Blind(morning)
		}
		if w.last < died || w.last-died > 60*day {
			t.Errorf("seed %d: noticed after %s", seed, dur(w.last-died))
		}
	}
}

// Feeds and shops close for lunch.
func TestLunchBreak(t *testing.T) {
	for _, x := range []struct {
		name                     string
		open, noon, reopen, shut int64 // minutes
		step                     int64
	}{
		{"Shanghai, every minute", 9*60 + 30, 11*60 + 30, 13 * 60, 15 * 60, 1},
		{"a shop, every 5 minutes", 9 * 60, 13 * 60, 15*60 + 55, 19 * 60, 5},
		{"a shop, every 15 minutes", 8*60 + 30, 12*60 + 45, 15 * 60, 19*60 + 30, 15},
		{"always on but for a break, every 5 minutes", 0, 13 * 60, 15*60 + 55, 24*60 - 1, 5},
	} {
		w := newWatch()
		died := int64(0)
		for d := range int64(100) {
			if d%7 >= 5 {
				continue
			}
			for m := x.open; m <= x.shut; m += x.step {
				if m <= x.noon || m >= x.reopen {
					died = monday + d*day + m*minute
					w.seen(died)
				}
			}
		}
		if w.alarms > 4 {
			t.Errorf("%s: %d alarms in 14 weeks", x.name, w.alarms)
		}
	}
}

// The first message of a device is sometimes sent before its clock is set.
func TestFirstArrivalLongAgo(t *testing.T) {
	for _, first := range []int64{5 * second, monday - 365*day, monday - 30*day} {
		w := newWatch()
		w.seen(first)
		for at := int64(monday); at <= monday+5*day; at += 5 * minute {
			w.seen(at)
		}
		if s, _ := w.Status("key"); s != OK {
			t.Errorf("first seen %s: %s", Clock(first), w.Why("key"))
		}
		w.Advance(monday + 5*day + hour)
		if s, _ := w.Status("key"); s != Missing {
			t.Errorf("first seen %s, dead for an hour: %s", Clock(first), w.Why("key"))
		}
	}
}

// A long silence is an outage, and not the rhythm of a key that has lived for a while.
func TestOffForLong(t *testing.T) {
	for _, x := range []struct {
		name         string
		on, off, too int64
	}{{"a week, then 75 days", 7 * day, 75 * day, 7 * day}, {"a Friday afternoon, then a weekend", 3 * hour, 64 * hour, 5 * hour}, {"two days, then a month", 2 * day, 30 * day, 6 * hour}} {
		w := newWatch()
		at := int64(monday)
		for end := at + x.on; at < end; at += 5 * minute {
			w.seen(at)
		}
		at += x.off
		for end := at + x.too; at < end; at += 5 * minute {
			w.seen(at)
		}
		w.Advance(at + 200*day)
		if late := w.last - at; late > 3*hour {
			t.Errorf("%s: its death was noticed after %s", x.name, dur(late))
		}
	}
}

// Jobs that say many things in a short time come once.
func TestRuns(t *testing.T) {
	for _, x := range []struct {
		name            string
		every, run, gap int64
		uneven          bool
		allowed         int
	}{
		{"every second for 5 minutes, daily", day, 5 * minute, second, false, 2},
		{"every second for 5 minutes, weekly", week, 5 * minute, second, false, 2},
		{"at any time for 10 minutes, daily", day, 10 * minute, 3 * second, true, 2},
		{"at any time for 10 minutes, weekly", week, 10 * minute, 3 * second, true, 2},
		{"every minute for 5 hours, monthly", 30 * day, 5 * hour, minute, false, 5},
		{"every minute for 3 hours, weekly", week, 3 * hour, minute, false, 3},
		{"every minute for 3 hours, daily", day, 3 * hour, minute, false, 3},
	} {
		r := rand.New(rand.NewPCG(7, 7))
		w := newWatch()
		at := int64(0)
		for i := range int64(26) {
			begin := monday + i*x.every + 14*hour + r.Int64N(4*minute)
			for at = begin; at < begin+x.run; {
				w.seen(at)
				if at += x.gap; x.uneven {
					at += r.Int64N(4 * x.gap)
				}
			}
		}
		if w.alarms > x.allowed {
			t.Errorf("%s: %d alarms in 26 runs", x.name, w.alarms)
		}
		w.Advance(at + 5*x.every)
		if w.last < at || w.last > at+4*x.every {
			t.Errorf("%s: its death was noticed after %s", x.name, dur(w.last-at))
		}
	}
}

// A gateway collects the readings of a sensor and delivers them every half hour. Nothing is ever missing.
func TestLateDelivery(t *testing.T) {
	for _, batch := range []int64{30 * minute, hour} {
		w := newWatch()
		for at := int64(monday); at < monday+60*day; at += batch {
			w.Advance(at)
			for x := at - batch + 5*minute; x <= at; x += 5 * minute {
				w.Seen("key", x)
			}
		}
		if w.alarms > 40 {
			t.Errorf("delivered every %s: %d alarms in 60 days", dur(batch), w.alarms)
		}
	}
}

// A roll is called among those who are there. History that is told afterwards accuses nobody.
func TestRollCallAndHistory(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 3))
	e, events := record()
	var releases []int64
	for at := int64(monday); len(releases) < 80; at += hour + r.Int64N(5*day) {
		releases = append(releases, at)
	}
	now := releases[len(releases)-1] + hour
	e.Advance(now)
	tell := func(from, to int) {
		for _, at := range releases {
			for i := from; i < to; i++ {
				e.Seen(fmt.Sprintf("web:%02d", i), at+int64(i)*second)
			}
		}
	}
	tell(0, 12)
	e.Advance(now + 75*second)
	tell(12, 16)
	e.Advance(now + 10*minute)
	if len(*events) > 0 {
		t.Errorf("%d events, the first is %+v", len(*events), (*events)[0])
	}
}

// What is told too late for the attendance sheet must not be written on it, in place of something else.
func TestTooLateForTheSheet(t *testing.T) {
	k := &rhythm{}
	k.mark(5000)
	before := k.sheet
	k.mark(5000 - sheetHours)
	k.mark(5000 - 3*sheetHours - 5)
	if k.sheet != before {
		t.Error("the sheet has changed")
	}
	if k.mark(5000 - sheetHours + 1); k.sheet == before {
		t.Error("the oldest hour was not written")
	}
}

// A date set by hand passes while nobody is listening: whoever knows that it came must have a minute to say so.
func TestDateWhileDown(t *testing.T) {
	for _, came := range []bool{true, false} {
		e, events := record()
		e.Advance(monday)
		e.ExpectBy("parcel", monday+10*minute)
		e.Advance(monday + 5*minute)
		e.Blind(monday + 20*minute)
		e.Advance(monday + 20*minute + 50*second)
		if len(*events) > 0 {
			t.Fatalf("it was accused too early: %+v", *events)
		}
		if came {
			e.Seen("parcel", monday+20*minute+50*second)
		}
		e.Advance(monday + 22*minute)
		if s, _ := e.Status("parcel"); (s == Missing) == came {
			t.Errorf("came: %v, but it is %s", came, s)
		}
	}
}

func TestEventsSayWhy(t *testing.T) {
	e, events := record()
	for d := range int64(20) {
		e.Advance(monday + d*day)
		e.Seen("a", monday+d*day)
	}
	e.Advance(monday + 20*day + 5*hour)
	e.Seen("a", monday+20*day) // it had come in time
	e.Advance(monday + 21*day + 5*hour)
	e.Delete("a")
	got := []string{}
	for _, ev := range *events {
		got = append(got, fmt.Sprintf("%v %v %s", ev.Missing, ev.Came, dur(ev.Late)))
	}
	if want := "true false 0ms, false true 0ms, true false 0ms, false false 0ms"; strings.Join(got, ", ") != want {
		t.Errorf("got %s", strings.Join(got, ", "))
	}
}

func TestReasons(t *testing.T) {
	say := func(times ...int64) string {
		w := newWatch()
		for _, at := range times {
			w.seen(at)
		}
		return strings.Join(w.Why("key"), " | ")
	}
	burst := []int64{}
	for i := range int64(500) {
		burst = append(burst, monday+i*4)
	}
	weekly, daily := []int64{}, []int64{}
	for i := range int64(6) {
		weekly, daily = append(weekly, monday+i*week), append(daily, monday+i*day)
	}
	for _, x := range []struct{ got, want string }{
		{say(burst...), "learning: 500 arrivals so far on 2 occasions, its silence means something after 4"},
		{say(weekly...), "patience: 1d 10h, doubled, because this rhythm has been seen only a few times"},
		{say(daily...), "it is too new to have a rhythm: its last 5 gaps go from 1d to 1d"},
	} {
		if !strings.Contains(x.got, x.want) {
			t.Errorf("got  %s\nwant %s", x.got, x.want)
		}
	}
}

// Unknown because of the outage in which it was due, and not because of a later one that was over in seconds.
func TestTheRightOutage(t *testing.T) {
	e, _ := record()
	for d := range int64(20) {
		e.Advance(monday + d*day + 3*hour)
		e.Seen("a", monday+d*day+3*hour)
	}
	e.Advance(monday + 20*day + 2*hour)
	e.Blind(monday + 20*day + 4*hour)
	e.Advance(monday + 20*day + 15*hour)
	e.Blind(monday + 20*day + 15*hour + 10*second)
	if why := e.Why("a")[0]; !strings.Contains(why, "unknown: noshow was not listening from "+Clock(monday+20*day+2*hour)) {
		t.Error(why)
	}
}

func TestDeleteMany(t *testing.T) {
	e := New()
	names := make([]string, 100_000)
	for i := range names {
		names[i] = fmt.Sprintf("order:%d", i)
		e.Seen(names[i], monday)
	}
	start := time.Now()
	for _, n := range names {
		if !e.Delete(n) {
			t.Fatal(n)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %v", d)
	}
}
