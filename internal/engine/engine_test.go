package engine

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type arrival struct {
	at  int64
	key string
}

// play tells the engine a list of arrivals, in order, and lets time pass until the end.
func play(e *Engine, list []arrival, end int64) {
	slices.SortFunc(list, func(a, b arrival) int {
		if a.at != b.at {
			return int(max(-1, min(1, a.at-b.at)))
		}
		return strings.Compare(a.key, b.key)
	})
	for _, a := range list {
		e.Advance(a.at)
		e.Seen(a.key, a.at)
	}
	e.Advance(end)
}

func all(string) bool { return true }

// record returns an engine that remembers what it said.
func record() (*Engine, *[]Event) {
	e, list := New(), &[]Event{}
	e.OnEvent = func(ev Event) { *list = append(*list, ev) }
	return e, list
}

func every(from, to, gap int64, key string) (list []arrival) {
	for t := from; t < to; t += gap {
		list = append(list, arrival{t, key})
	}
	return list
}

func TestHeartbeatStops(t *testing.T) {
	e, events := record()
	stop := monday + 10*day
	play(e, every(monday, stop+1, day, "backup"), stop+26*hour)
	if s, _ := e.Status("backup"); s != Late || len(*events) != 0 {
		t.Errorf("two hours late: %s, %v", s, *events)
	}
	if at, _ := e.Expected("backup"); at != stop+day {
		t.Errorf("expected at %s", Clock(at))
	}
	e.Advance(stop + 40*day)
	want := Event{At: stop + day + day/10, Key: "backup", Missing: true, Incident: 1}
	if len(*events) != 1 || (*events)[0] != want {
		t.Errorf("got %v, want %v", *events, want)
	}
	e.Seen("backup", stop+40*day)
	if s, _ := e.Status("backup"); s != OK || len(*events) != 2 || (*events)[1].Late != 39*day || len(e.Incidents()) != 0 {
		t.Errorf("after it came back: %s, %v, %v", s, (*events)[1:], e.Incidents())
	}
	if at := e.Limit("backup"); at != stop+41*day+day/10 {
		t.Errorf("an outage must teach nothing, but now it waits until %s", Clock(at))
	}
}

func TestLearning(t *testing.T) {
	e := New()
	for i := range int64(4) {
		e.Advance(monday + i*hour)
		e.Seen("a", monday+i*hour)
		want := Learning
		if i == 3 {
			want = OK
		}
		if s, _ := e.Status("a"); s != want {
			t.Errorf("after %d arrivals: %s, want %s", i+1, s, want)
		}
	}
	if _, known := e.Status("b"); known {
		t.Error("a key that nobody has mentioned")
	}
	if e.Seen("a", monday+3*hour) || e.Seen("a", monday+hour) {
		t.Error("the same arrival, or an older one, is not news")
	}
	if e.Arrivals() != 4 {
		t.Errorf("%d arrivals", e.Arrivals())
	}
}

// Fifty sensors, each with its own phase, on one power line.
func TestPowerCut(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	cut, back := monday+5*day+14*hour+32*minute, monday+5*day+17*hour
	var list []arrival
	for s := range 50 {
		for at := monday + r.Int64N(5*minute); at < monday+9*day; at += 5*minute + r.Int64N(4000) {
			if at < cut || at > back {
				list = append(list, arrival{at, fmt.Sprintf("site:%02d", s)})
			}
		}
	}
	e, _ := record()
	var seen []Incident
	e.OnEvent = func(ev Event) {
		if ev.Missing && (len(seen) == 0 || seen[len(seen)-1].ID != ev.Incident) {
			seen = append(seen, e.Incidents()[0])
		}
	}
	play(e, list, monday+9*day)
	if len(seen) != 1 {
		t.Fatalf("%d incidents: %v", len(seen), seen)
	}
	i := seen[0]
	if len(i.Missing) != 1 || len(i.Late) != 49 || i.From > cut || i.To < cut || i.To-i.From > 20*second || i.Since > cut+15*minute {
		t.Errorf("at the first alarm: %d missing, %d late, silent since between %s and %s, since %s", len(i.Missing), len(i.Late), Clock(i.From), Clock(i.To), Clock(i.Since))
	}
	if n := len(e.Missing(all)); n != 0 {
		t.Errorf("%d still missing after the power is back", n)
	}
}

// market is a group of daily series that arrive together on weekdays, except on the holiday.
func market(keys, days int, holiday int, r *rand.Rand) (list []arrival) {
	for d := range days {
		if date := time.UnixMilli(monday + int64(d)*day).UTC(); !workday(date) || d == holiday {
			continue
		}
		wave := monday + int64(d)*day + 18*hour + r.Int64N(5*minute)
		for k := range keys {
			list = append(list, arrival{wave + r.Int64N(10*minute), fmt.Sprintf("prices:%03d", k)})
		}
	}
	return list
}

func TestPartOfAGroupStops(t *testing.T) {
	const keys, days, holiday, last = 640, 75, 45, 67 // day 67 is a Friday
	for _, stopped := range []int{1, 164, 400, 640} {
		r := rand.New(rand.NewPCG(uint64(stopped), 2))
		var list []arrival
		for _, a := range market(keys, days, holiday, r) {
			var k int
			fmt.Sscanf(a.key, "prices:%d", &k)
			if k >= stopped || a.at < monday+(last+1)*day {
				list = append(list, a)
			}
		}
		e, events := record()
		var holidays, incidents []int64
		e.OnEvent = func(ev Event) {
			*events = append(*events, ev)
			if ev.Missing && ev.At < monday+60*day && !slices.Contains(holidays, ev.Incident) {
				holidays = append(holidays, ev.Incident)
			} else if ev.Missing && ev.At > monday+60*day && !slices.Contains(incidents, ev.Incident) {
				incidents = append(incidents, ev.Incident)
			}
		}
		play(e, list, monday+(last+4)*day)
		if len(holidays) != 1 {
			t.Errorf("%d stopped: the holiday made %d incidents, want 1 for the whole group", stopped, len(holidays))
		}
		missing := slices.Sorted(slices.Values(e.Missing(all)))
		if len(incidents) != 1 || len(missing) != stopped || missing[stopped-1] != fmt.Sprintf("prices:%03d", stopped-1) {
			t.Errorf("%d stopped: %d missing in %d incidents", stopped, len(missing), len(incidents))
		}
		i := e.Incidents()[0]
		if first := monday + (last+3)*day + 18*hour; i.Since < first || i.Since > first+4*hour || i.From > monday+(last+1)*day { // the first Monday
			t.Errorf("%d stopped: noticed at %s", stopped, Clock(i.Since))
		}
	}
}

// Two failures in one group, three days apart, are two stories.
func TestTwoFailures(t *testing.T) {
	var list []arrival
	for j := range int64(20) {
		n := int64(40)
		switch j {
		case 3:
			n = 30
		case 7:
			n = 33
		}
		list = append(list, every(monday+j*minute, monday+j*minute+n*day, day, fmt.Sprintf("job:%02d", j))...)
	}
	e := New()
	play(e, list, monday+39*day+2*hour)
	i := e.Incidents()
	if len(i) != 2 || !reflect.DeepEqual(i[0].Missing, []string{"job:07"}) || !reflect.DeepEqual(i[1].Missing, []string{"job:03"}) {
		t.Errorf("got %v", i)
	}
}

// Servers that report after every release. Nobody knows when the next release will be, so no clock can tell that one did not report.
func TestRollCall(t *testing.T) {
	for _, c := range []struct {
		keys, dead int
		waves      float64 // how many waves it may miss before we notice (the median)
		wrong      float64 // healthy keys accused, per 1000 waves of the whole group
	}{{12, 1, 1, 1}, {40, 10, 1, 4}, {3, 1, 1, 1}} {
		var missed []float64
		wrong, waves, unnoticed := 0, 0, 0
		for seed := range uint64(20) {
			r := rand.New(rand.NewPCG(seed, 3))
			e := New()
			now := monday
			var list []arrival
			var starts []int64
			const die = 80
			for w := range 110 {
				now += int64(r.ExpFloat64()*24*H) + 20*minute
				starts = append(starts, now)
				for k := range c.keys {
					if k >= c.dead || w < die {
						list = append(list, arrival{now + r.Int64N(10*minute), fmt.Sprintf("web:%02d", k)})
					}
				}
			}
			waves += len(starts)
			found := map[string]bool{}
			e.OnEvent = func(ev Event) {
				var k int
				fmt.Sscanf(ev.Key, "web:%d", &k)
				switch {
				case !ev.Missing || found[ev.Key]:
				case k >= c.dead || ev.At < starts[die]:
					wrong++
				default:
					found[ev.Key] = true
					n := 0
					for _, s := range starts[die:] {
						if s < ev.At {
							n++
						}
					}
					missed = append(missed, float64(n))
				}
			}
			play(e, list, now+hour)
			unnoticed += c.dead - len(found)
		}
		if m := quantile(missed, .5); m > c.waves || unnoticed > 0 || 1000*float64(wrong)/float64(waves) > 1000*c.wrong {
			t.Errorf("%d of %d stop: noticed after %v waves, %d never; %d healthy ones accused in %d waves", c.dead, c.keys, m, unnoticed, wrong, waves)
		} else {
			t.Logf("%d of %d stop: noticed after %v waves; %d healthy ones accused in %d waves", c.dead, c.keys, m, wrong, waves)
		}
	}
}

func TestExpectEvery(t *testing.T) {
	e, events := record()
	e.Advance(monday)
	e.ExpectEvery("yearly", 366*day, 5*day)
	if s, _ := e.Status("yearly"); s != OK || e.Limit("yearly") != monday+371*day {
		t.Errorf("never seen: %s, limit %s", s, Clock(e.Limit("yearly")))
	}
	e.Advance(monday + 367*day)
	if s, _ := e.Status("yearly"); s != Late {
		t.Errorf("after 367 days: %s", s)
	}
	e.Advance(monday + 372*day)
	if s, _ := e.Status("yearly"); s != Missing || (*events)[0].At != monday+371*day {
		t.Errorf("after 372 days: %s, %v", s, *events)
	}
	e.Seen("yearly", monday+372*day)
	if e.Limit("yearly") != monday+(372+371)*day || (*events)[1].Late != 6*day {
		t.Errorf("limit %s, %v", Clock(e.Limit("yearly")), (*events)[1:])
	}
	e.ExpectAuto("yearly")
	if s, _ := e.Status("yearly"); s != Learning || e.Limit("yearly") != 0 {
		t.Errorf("back to what was learned: %s", s)
	}
}

// Setting a limit on a key that is already missing must not hide it, unless the limit is still to come.
func TestExpectOnAMissingKey(t *testing.T) {
	e, events := record()
	play(e, every(monday, monday+10*day, day, "a"), monday+12*day)
	e.ExpectEvery("a", 2*day, hour)
	if s, _ := e.Status("a"); s != Missing || len(*events) != 1 {
		t.Errorf("limit already past: %s, %v", s, *events)
	}
	e.ExpectEvery("a", 9*day, hour)
	if s, _ := e.Status("a"); s != OK || len(*events) != 2 || (*events)[1].Missing || len(e.Incidents()) != 0 {
		t.Errorf("limit to come: %s, %v", s, *events)
	}
}

func TestExpectBy(t *testing.T) {
	e, events := record()
	e.Advance(monday)
	for _, k := range []string{"delivery:42", "delivery:43", "delivery:44"} {
		e.ExpectBy(k, monday+5*day)
	}
	e.Advance(monday + 3*day)
	e.Seen("delivery:42", monday+3*day)
	if s, _ := e.Status("delivery:43"); s != OK {
		t.Errorf("before the date: %s", s)
	}
	e.Advance(monday + 5*day)
	if len(*events) != 0 {
		t.Errorf("on the last millisecond: %v", *events)
	}
	e.Advance(monday + 5*day + 1)
	if got := e.Missing(all); !reflect.DeepEqual(got, []string{"delivery:43", "delivery:44"}) {
		t.Errorf("missing %v", got)
	}
	if n := len(e.Incidents()); n != 1 {
		t.Errorf("%d incidents", n)
	}
	e.Advance(monday + 6*day)
	e.Seen("delivery:43", monday+6*day)
	e.Delete("delivery:44")
	if got := e.Missing(all); len(got) != 0 || len(*events) != 4 || (*events)[2].Late != day || (*events)[3].Late != 0 || len(e.Incidents()) != 0 {
		t.Errorf("missing %v, events %v", got, *events)
	}
	e.Advance(monday + 100*day)
	if len(*events) != 4 {
		t.Errorf("a date is waited for only once: %v", (*events)[4:])
	}
}

// "It must come within ten seconds" is not satisfied by what came before the question.
func TestExpectByIgnoresThePast(t *testing.T) {
	e := New()
	e.Advance(monday)
	e.Seen("a", monday)
	e.Advance(monday + hour)
	e.ExpectBy("a", monday+hour+10*second)
	e.Seen("a", monday+hour-2*minute) // an old arrival, told late
	e.Advance(monday + 2*hour)
	if s, _ := e.Status("a"); s != Missing {
		t.Errorf("got %s", s)
	}
}

// A year of history is told in a moment. Nobody is judged until the story is over, then the key that stopped months ago is found at once, and
// the living are not accused.
func TestImport(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	list := market(40, 200, -1, r)
	now := monday + 200*day + 3*hour
	e, events := record()
	e.Advance(now)
	for i, a := range list {
		if a.key == "prices:007" && a.at > monday+100*day {
			continue
		}
		e.Advance(now + int64(i/100))
		e.Seen(a.key, a.at)
	}
	if len(*events) != 0 {
		t.Fatalf("judged during the import: %v", (*events)[0])
	}
	e.Advance(now + 2*minute)
	if got := e.Missing(all); !reflect.DeepEqual(got, []string{"prices:007"}) || len(*events) != 1 {
		t.Errorf("missing %v after %d events", got, len(*events))
	}
	if since := e.Limit("prices:007"); since > monday+105*day {
		t.Errorf("missing since %s", Clock(since))
	}
}

func TestDelete(t *testing.T) {
	e := New()
	play(e, append(every(monday, monday+10*day, day, "g:a"), every(monday, monday+20*day, day, "g:b")...), monday+20*day)
	if !e.Delete("g:a") || e.Delete("g:a") || !e.Delete("g:b") {
		t.Error("a key can be deleted once")
	}
	if e.Len() != 0 || len(e.groups) != 0 || len(e.queue) != 0 {
		t.Errorf("left behind: %d keys, %d groups, %d timers", e.Len(), len(e.groups), len(e.queue))
	}
}

func TestIdle(t *testing.T) {
	e := New()
	e.Advance(monday)
	e.Seen("order:1", monday)
	e.Seen("backup", monday)
	e.ExpectBy("delivery:1", monday+100*day)
	e.ExpectEvery("backup", day, 0)
	e.Advance(monday + 50*day)
	e.Seen("order:2", monday+50*day)
	if got := e.Idle(monday + day); !reflect.DeepEqual(got, []string{"order:1"}) {
		t.Errorf("got %v", got)
	}
}

func dump(e *Engine) (out []byte) {
	e.Save(func(r []byte) { out = append(append(out, r...), '\n') })
	return out
}

func reload(t *testing.T, e *Engine) *Engine {
	t.Helper()
	n := New()
	e.Save(func(r []byte) {
		if err := n.Load(bytes.Clone(r)); err != nil {
			t.Fatalf("%q: %v", r, err)
		}
	})
	return n
}

// step does something at random, the same thing for the same random numbers.
func step(e *Engine, r *rand.Rand, names []string, now int64) {
	name := names[r.IntN(len(names))]
	switch x := r.IntN(100); {
	case x < 85:
		e.Advance(now)
		e.Seen(name, now-max(0, r.Int64N(20*hour)-19*hour))
	case x < 88:
		e.Advance(now)
		e.ExpectBy(name, now+r.Int64N(2*day))
	case x < 91:
		e.Advance(now)
		e.ExpectEvery(name, 1+r.Int64N(2*day), r.Int64N(hour))
	case x < 93:
		e.Advance(now)
		if e.keys[name] != nil {
			e.ExpectAuto(name)
		}
	case x < 95:
		e.Advance(now)
		e.Delete(name)
	default:
		e.Blind(now)
	}
}

// Whatever happens, an engine that was saved and read back behaves like the one that kept running, and one that was asked the time at every
// moment like the one that was asked only when something happened.
func TestSavedAndRestoredIsTheSame(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 5))
		var names []string
		for g := range 3 {
			for k := range 1 + r.IntN(8) {
				names = append(names, fmt.Sprintf("g%d:%d", g, k))
			}
		}
		names = append(names, "alone")
		a, ea := record()
		b, eb := record()
		now := monday
		for i := range 1500 {
			if r.IntN(3) == 0 {
				now += r.Int64N(3 * hour)
			} else {
				now += r.Int64N(5 * minute)
			}
			for b.now < now-minute && r.IntN(4) > 0 && len(b.queue) > 0 { // b looks at the clock more often
				b.Advance(b.now + 1 + r.Int64N(now-b.now))
			}
			if b.now > a.now { // a silence of our own starts when we last looked, so both must have looked at the same moment
				a.Advance(b.now)
			}
			step(a, rand.New(rand.NewPCG(seed, uint64(i))), names, now)
			step(b, rand.New(rand.NewPCG(seed, uint64(i))), names, now)
			if r.IntN(40) == 0 {
				n := reload(t, b)
				if !bytes.Equal(dump(n), dump(b)) {
					t.Fatalf("seed %d, step %d: saved, read back and saved again, it is different", seed, i)
				}
				n.OnEvent = b.OnEvent
				b = n
			}
		}
		if !reflect.DeepEqual(*ea, *eb) {
			t.Fatalf("seed %d: %d events against %d", seed, len(*ea), len(*eb))
		}
		if !bytes.Equal(dump(a), dump(b)) {
			t.Fatalf("seed %d: the same story, two different states", seed)
		}
		if len(*ea) == 0 {
			t.Errorf("seed %d: nothing ever went missing, the test proves nothing", seed)
		}
	}
}

// Things that must be true at every moment.
func TestInvariants(t *testing.T) {
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 6))
		names := []string{"a", "b", "g:1", "g:2", "g:3", "g:4", "h:1", "h:2"}
		e := New()
		open := map[string]bool{}
		e.OnEvent = func(ev Event) {
			if open[ev.Key] == ev.Missing {
				t.Fatalf("seed %d: %s was told twice in the same way", seed, ev.Key)
			}
			open[ev.Key] = ev.Missing
		}
		now := monday
		for i := range 3000 {
			now += r.Int64N(2 * hour)
			step(e, r, names, now)
			e.Advance(now)
			missing := e.Missing(all)
			for name, k := range e.keys {
				s, _ := e.Status(name)
				limit, _ := k.limit()
				switch {
				case (s == Missing) != slices.Contains(missing, name) || (s == Missing) != open[name]:
					t.Fatalf("seed %d, step %d: %s is %s, but MISSING says %v and the events %v", seed, i, name, s, missing, open[name])
				case s != Missing && limit != 0 && limit < now && k.hold < now:
					t.Fatalf("seed %d, step %d: %s should have gone missing at %s", seed, i, name, Clock(limit))
				case s != Missing && limit != 0 && k.timer.pos == 0:
					t.Fatalf("seed %d, step %d: nobody is watching %s", seed, i, name)
				case k.missing != 0 && k.in == nil:
					t.Fatalf("seed %d, step %d: %s is missing outside of any incident", seed, i, name)
				case len(e.Why(name)) < 2 && s != Learning || !strings.HasPrefix(e.Why(name)[0], string(s)):
					t.Fatalf("seed %d, step %d: %s is %s, but WHY says %q", seed, i, name, s, e.Why(name))
				}
			}
			for _, x := range e.Incidents() {
				if e.Describe(x) == "" {
					t.Fatal("an incident without words")
				}
			}
		}
	}
}

func TestLoadRefusesNonsense(t *testing.T) {
	e := New()
	play(e, append(every(monday, monday+10*day, day, "g:a"), every(monday, monday+20*day, day, "g:b")...), monday+20*day)
	var records [][]byte
	e.Save(func(r []byte) { records = append(records, bytes.Clone(r)) })
	for i := range records {
		n := New()
		for _, r := range records[:i] {
			if err := n.Load(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := n.Load(records[i][:len(records[i])-1]); err == nil {
			t.Errorf("record %d without its last byte was accepted", i)
		}
		if err := n.Load(append(bytes.Clone(records[i]), 0)); err == nil {
			t.Errorf("record %d with one more byte was accepted", i)
		}
	}
	for _, r := range [][]byte{{}, {'x'}, {'k'}, {'i', 2, 2, 2, 2}, {'e', 4}} {
		if err := New().Load(r); err == nil {
			t.Errorf("%q was accepted", r)
		}
	}
}

func FuzzLoad(f *testing.F) {
	e := New()
	play(e, append(every(monday, monday+10*day, day, "g:a"), every(monday, monday+20*day, day, "g:b")...), monday+20*day)
	e.Save(func(r []byte) { f.Add(bytes.Clone(r)) })
	f.Fuzz(func(t *testing.T, r []byte) {
		n := New()
		n.Load([]byte{'g', 2, 'g', 0, 2, 0, 0, 0, 0, 0, 0, 0, 0})
		n.Load(r)
	})
}
