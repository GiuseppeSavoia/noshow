package main

import (
	"cmp"
	"math/rand/v2"
	"slices"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
)

const second = 1000 // the engine counts milliseconds

// scoreNoshow lets noshow watch every key alone, in an engine of its own, so that a rule is compared with other rules. It is given the
// arrivals one by one, exactly as the server would, and has no number that could be tuned.
func scoreNoshow(keys []keyed, past [][]*past, cuts []stop) *result {
	r := &result{}
	cutAt := map[stop]int{}
	for _, c := range cuts {
		cutAt[c]++ // the same one may have been drawn twice
	}
	for n, key := range keys {
		var alarm int64
		e := engine.New()
		e.OnEvent = func(ev engine.Event) {
			if ev.Missing {
				alarm = ev.At
			}
		}
		for i, t := range key.at {
			alarm = 0
			e.Advance(t * second)
			if i > warmup {
				r.judged++
				if alarm != 0 {
					r.alarmed(float64(alarm)/second, key, i, past[n][i-1].usual)
				}
			}
			e.Seen(key.key, t*second)
			for range cutAt[stop{n, i}] {
				if limit := e.Limit(key.key); limit == 0 {
					r.blind++
				} else {
					r.stopped(float64(limit)/second, float64(key.at[i+1]), past[n][i].usual)
				}
			}
		}
	}
	return r
}

const (
	draws  = 20
	nearby = 10 // usual gaps after the stop in which healthy keys are watched, too
)

// outage is what happens when a quarter of the keys of a data set stop at the same moment, while all of them share an engine.
type outage struct {
	stopped, found int
	delays         []float64 // of those found: usual gaps after the first arrival that did not come
	accused        int       // healthy keys with a wrong alarm soon after
	healthy        int
	alarms         int // incidents that contain a key that has stopped: what a person would have been told
}

func stopQuarter(keys []keyed, past [][]*past, seed uint64) outage {
	r := rand.New(rand.NewPCG(stopsSeed, 100+seed))
	type event struct {
		at     int64
		key, i int
	}
	var all []event
	for n, k := range keys {
		for i, t := range k.at {
			all = append(all, event{t, n, i})
		}
	}
	slices.SortFunc(all, func(a, b event) int { return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.key, b.key)) })
	first, last := all[0].at, all[len(all)-1].at
	when := first + int64((0.3+0.6*r.Float64())*float64(last-first)) // never in the first days, nor in the last

	names := map[string]int{}
	for n, k := range keys {
		names[k.key] = n
	}
	var out outage
	lastSeen := make([]int, len(keys)) // index of the last arrival of each key, -1 = none
	for n := range lastSeen {
		lastSeen[n] = -1
	}
	cut := map[int]int{} // stopped keys, and the index of their last arrival
	noticed := map[int]bool{}
	incidents := map[int64]bool{}
	accused := map[int]bool{}
	e := engine.New()
	e.OnEvent = func(ev engine.Event) {
		if !ev.Missing || ev.At <= when*second {
			return
		}
		n := names[ev.Key]
		if i, stopped := cut[n]; stopped {
			usual := past[n][i].usual
			if d := max(0, float64(ev.At)/second-float64(keys[n].at[i+1])) / usual; d <= horizon && !noticed[n] {
				noticed[n] = true
				out.delays = append(out.delays, d)
				incidents[ev.Incident] = true
			}
			return
		}
		i := lastSeen[n]
		if i < warmup || i+1 >= len(keys[n].at) || float64(ev.At)/second > float64(when)+nearby*past[n][i].usual {
			return
		}
		var one result
		one.alarmed(float64(ev.At)/second, keys[n], i+1, past[n][i].usual)
		if one.wrong > 0 {
			accused[n] = true
		}
	}
	drawn := false
	for _, x := range all {
		if x.at > when && !drawn {
			drawn = true
			e.Advance(when * second)
			var active []int
			for n, k := range keys {
				if i := lastSeen[n]; i >= warmup && i+1 < len(k.at) {
					if s, _ := e.Status(k.key); s != engine.Missing {
						active = append(active, n)
					}
				}
			}
			r.Shuffle(len(active), func(i, j int) { active[i], active[j] = active[j], active[i] })
			for _, n := range active[:len(active)/4] {
				cut[n] = lastSeen[n]
			}
			out.stopped, out.healthy = len(cut), len(active)-len(cut)
		}
		if _, stopped := cut[x.key]; stopped {
			continue
		}
		e.Advance(x.at * second)
		e.Seen(keys[x.key].key, x.at*second)
		lastSeen[x.key] = x.i
	}
	out.found, out.accused, out.alarms = len(out.delays), len(accused), len(incidents)
	return out
}
