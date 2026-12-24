package main

import (
	"math"
	"math/rand/v2"
	"slices"
	"sync"
)

// The rules of the exam. They were written, and committed, before any of the data was downloaded: see PROTOCOL.md.
const (
	warmup    = 16  // gaps that every rule may watch before it is scored
	shortest  = 40  // arrivals that a key needs to take part
	stops     = 400 // silences created on purpose, per data set
	horizon   = 40  // usual gaps after which a silence that nobody noticed counts as missed
	regular   = 50  // a silence is one that the key makes regularly if at least 1 gap in this many is about as long, or longer
	stopsSeed = 20261224
)

// An alarm is raised when a key has been silent for too long, and ends with its next arrival.
type alarm struct{ at, until int64 } // until 0: it never came back

// keyed are the arrival times of one key, in order.
type keyed struct {
	key      string
	at       []int64
	ordinary int64 // with hindsight: silences up to this length are regular for this key
}

// newKeyed looks at the whole life of the key, future included: only the judge may do that.
func newKeyed(key string, at []int64) keyed {
	gaps := make([]int64, len(at)-1)
	for i := range gaps {
		gaps[i] = at[i+1] - at[i]
	}
	slices.Sort(gaps)
	return keyed{key, at, gaps[len(gaps)-1-len(gaps)/regular] * 10 / 9}
}

func byKey(list []arrival) []keyed {
	m := map[string][]int64{}
	for _, a := range list {
		m[a.key] = append(m[a.key], a.at)
	}
	var out []keyed
	for k, at := range m {
		slices.Sort(at)
		if at = slices.Compact(at); len(at) >= shortest {
			out = append(out, newKeyed(k, at))
		}
	}
	slices.SortFunc(out, func(a, b keyed) int {
		if a.key < b.key {
			return -1
		}
		return 1
	})
	return out
}

// A stop is a silence made on purpose: the key is cut after arrival i, so the first arrival that is really missed is i+1.
type stop struct{ key, i int }

func drawStops(keys []keyed) []stop {
	r := rand.New(rand.NewPCG(stopsSeed, 1))
	out := make([]stop, stops)
	for n := range out {
		k := r.IntN(len(keys))
		out[n] = stop{k, warmup + r.IntN(len(keys[k].at)-warmup-1)}
	}
	return out
}

type result struct {
	judged    int       // arrivals that the rule had an opinion about
	wrong     int       // alarms about nothing: see alarmed
	justified int       // the other alarms
	blind     int       // stops at which the rule had no opinion, or that it did not notice within the horizon
	delays    []float64 // for the other stops: usual gaps between the arrival that did not come and the alarm
}

func (r *result) wrongPer1000() float64 { return 1000 * float64(r.wrong) / float64(max(1, r.judged)) }

// delay is a quantile over all stops: those that were not noticed took for ever.
func (r *result) delay(q float64) float64 {
	n := len(r.delays) + r.blind
	if n == 0 {
		return math.NaN()
	}
	s := slices.Sorted(slices.Values(r.delays))
	if i := int(q*float64(n-1) + 0.5); i < len(s) {
		return s[i]
	}
	return math.Inf(1)
}

// alarmed scores an alarm raised at `at` during the silence that ends with arrival i. It was wrong if the key was only late (it came less
// than one usual gap after the alarm), or if this key is regularly silent for that long, whatever the day: a weekend, a night.
func (r *result) alarmed(at float64, k keyed, i int, usual float64) {
	if float64(k.at[i])-at < usual || k.at[i]-k.at[i-1] <= k.ordinary {
		r.wrong++
	} else {
		r.justified++
	}
}

func (r *result) stopped(at, missed, usual float64) {
	d := max(0, at-missed) / usual
	if d > horizon {
		r.blind++
		return
	}
	r.delays = append(r.delays, d)
}

func scoreRival(v rival, k float64, keys []keyed, past [][]*past, cuts []stop) *result {
	r := &result{}
	for n, key := range keys {
		for i := warmup; i+1 < len(key.at); i++ {
			p := past[n][i]
			r.judged++
			if at := float64(p.last) + v.slack(p, k); float64(key.at[i+1]) > at {
				r.alarmed(at, key, i+1, p.usual)
			}
		}
	}
	for _, c := range cuts {
		p := past[c.key][c.i]
		r.stopped(float64(p.last)+v.slack(p, k), float64(keys[c.key].at[c.i+1]), p.usual)
	}
	return r
}

// tuned gives a rival the best k that it could have had on this very exam: the least patient one that is wrong no more often than noshow.
// nil if no k is patient enough.
func tuned(v rival, limit float64, keys []keyed, past [][]*past, cuts []stop) (float64, *result) {
	for ks := range slices.Chunk(v.ks, 6) { // six at a time, only to be faster
		results := make([]*result, len(ks))
		var wg sync.WaitGroup
		for i, k := range ks {
			wg.Go(func() { results[i] = scoreRival(v, k, keys, past, cuts) })
		}
		wg.Wait()
		for i, r := range results {
			if r.wrongPer1000() <= limit {
				return ks[i], r
			}
		}
	}
	return 0, nil
}
