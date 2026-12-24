package main

import (
	"math"
	"slices"
)

// The rivals. Each one is a rule of the form "silent for longer than ...", with one number k that decides how patient it is.
//
//	k x usual gap      last + k * median(last 16 gaps)      what an attentive person would set by hand
//	k x longest gap    last + k * max(all gaps so far)      the one-line SQL query in the README
//	mean + k sigma     last + mean + k * stddev             the phi accrual failure detector: phi 8 is k 5.6
type rival struct {
	name  string
	ks    []float64 // from hasty to patient
	slack func(p *past, k float64) float64
}

var rivals = []rival{
	{"k x usual gap", grid(1, 60), func(p *past, k float64) float64 { return k * p.usual }},
	{"k x longest gap", grid(0.5, 20), func(p *past, k float64) float64 { return k * p.longest }},
	{"mean + k sigma", append([]float64{0}, grid(0.25, 60)...), func(p *past, k float64) float64 { return p.mean + k*p.sigma }},
}

// grid goes from lo to hi in steps of 5%.
func grid(lo, hi float64) (ks []float64) {
	for k := lo; k < hi*1.05; k *= 1.05 {
		ks = append(ks, k)
	}
	return ks
}

// past is what a rule can know about one key right after an arrival. Times are seconds.
type past struct {
	last                        int64
	usual, longest, mean, sigma float64
}

// histories returns the state after every arrival; nil during the warm-up.
func histories(at []int64) []*past {
	out := make([]*past, len(at))
	var gaps []float64
	longest := 0.0
	for i := 1; i < len(at); i++ {
		g := float64(at[i] - at[i-1])
		gaps = append(gaps, g)
		longest = max(longest, g)
		if len(gaps) < warmup {
			continue
		}
		p := &past{last: at[i], longest: longest, usual: usualGap(gaps)}
		window := gaps[max(0, len(gaps)-1000):] // the window of the original implementations
		for _, x := range window {
			p.mean += x / float64(len(window))
		}
		for _, x := range window {
			p.sigma += (x - p.mean) * (x - p.mean) / float64(len(window))
		}
		p.sigma = math.Sqrt(p.sigma)
		out[i] = p
	}
	return out
}

func usualGap(gaps []float64) float64 {
	last := slices.Sorted(slices.Values(gaps[max(0, len(gaps)-16):]))
	return last[(len(last)-1)/2]
}
