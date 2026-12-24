package main

import (
	"math"
	"testing"
)

const d = 86400

func series(name string, gaps ...int64) keyed {
	at := []int64{0}
	for _, g := range gaps {
		at = append(at, at[len(at)-1]+g)
	}
	return newKeyed(name, at)
}

func repeat(n int, gaps ...int64) (out []int64) {
	for range n {
		out = append(out, gaps...)
	}
	return out
}

func histOf(keys []keyed) (out [][]*past) {
	for _, k := range keys {
		out = append(out, histories(k.at))
	}
	return out
}

func TestHistories(t *testing.T) {
	k := series("a", repeat(10, d, d, d, d, 3*d)...)
	h := histories(k.at)
	if h[warmup-1] != nil || h[warmup] == nil {
		t.Fatal("the warm-up must last exactly", warmup, "gaps")
	}
	p := h[40]
	if p.usual != d || p.longest != 3*d || math.Abs(p.mean-1.4*d) > 1e-6 || math.Abs(p.sigma-0.8*d) > 1e-6 {
		t.Errorf("got %+v", p)
	}
}

// A daily job that is once 6 hours late, and once really skips a day.
func TestAlarmsAreClassified(t *testing.T) {
	gaps := repeat(60, d)
	gaps = append(gaps, d+6*3600)
	gaps = append(gaps, repeat(60, d)...)
	gaps = append(gaps, 2*d+3600)
	gaps = append(gaps, repeat(60, d)...)
	keys := []keyed{series("a", gaps...)}
	for k, want := range map[float64][2]int{
		1.02: {1, 1}, // the late one was only late, the skipped day was real
		1.1:  {2, 0}, // now the skipped day comes back 22.6 hours after the alarm: too little to prove anything
		1.5:  {1, 0},
		2.5:  {0, 0},
	} {
		if r := scoreRival(rivals[0], k, keys, histOf(keys), nil); r.wrong != want[0] || r.justified != want[1] || r.judged != len(gaps)-warmup {
			t.Errorf("k=%v: wrong %d, justified %d, judged %d; want %v", k, r.wrong, r.justified, r.judged, want)
		}
	}
}

// An alarm every weekend is wrong every weekend, however long the weekend is. A week of silence is not.
func TestRegularSilencesAreNotNews(t *testing.T) {
	gaps := repeat(30, d, d, d, d, 3*d)
	gaps = append(gaps, 7*d)
	gaps = append(gaps, repeat(30, d, d, d, d, 3*d)...)
	keys := []keyed{series("a", gaps...)}
	r := scoreRival(rivals[1], 0.5, keys, histOf(keys), nil) // longest gap 3 days: cries after a day and a half
	if r.wrong != 27+0 || r.justified != 1 {
		t.Errorf("wrong %d, justified %d", r.wrong, r.justified)
	}
}

func TestDelays(t *testing.T) {
	keys := []keyed{series("a", repeat(30, d, d, d, d, 3*d)...)}
	past := histOf(keys)
	weekday, friday := 41, 44 // after these arrivals the next gap is 1 day and 3 days
	if g := keys[0].at[weekday+1] - keys[0].at[weekday]; g != d {
		t.Fatal(g)
	}
	if g := keys[0].at[friday+1] - keys[0].at[friday]; g != 3*d {
		t.Fatal(g)
	}
	r := scoreRival(rivals[1], 1, keys, past, []stop{{0, weekday}, {0, friday}})
	if len(r.delays) != 2 || r.delays[0] != 2 || r.delays[1] != 0 {
		t.Errorf("one times the longest gap: got %v, want 2 days late on a weekday and none after a friday", r.delays)
	}
	if r := scoreRival(rivals[0], 60, keys, past, []stop{{0, weekday}}); r.blind != 1 {
		t.Error("a silence noticed after the horizon must count as missed")
	}
}

func TestTunedRivalIsTheHastiestAllowed(t *testing.T) {
	keys := []keyed{series("a", repeat(30, d, d, d, d, 3*d)...)}
	past := histOf(keys)
	k, r := tuned(rivals[1], 0, keys, past, drawStops(keys))
	if r == nil || k < 1 || k > 1.06 {
		t.Errorf("got k=%v: with a longest gap of 3 days, just above 1 is enough", k)
	}
	if again, _ := tuned(rivals[1], 0, keys, past, drawStops(keys)); again != k {
		t.Error("the draw must not change between two calls")
	}
}
