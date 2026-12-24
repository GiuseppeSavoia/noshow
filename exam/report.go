package main

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
)

// margin is a difference between two median delays, in usual gaps, that means nothing: see PROTOCOL.md.
const margin = 0.1 + 1e-9

// report writes the results as Markdown.
func report(w io.Writer) error {
	fmt.Fprintln(w, "# Results\n\nWritten by `go run ./exam score`. What is measured, and why, is in [PROTOCOL.md](PROTOCOL.md).")
	fmt.Fprintln(w, "\n## One key at a time")
	verdicts := map[string][]string{}
	var crowds []string
	for _, src := range sources {
		list, err := load(src.name)
		if err != nil {
			return err
		}
		keys := byKey(list)
		past := make([][]*past, len(keys))
		for n, k := range keys {
			past[n] = histories(k.at)
		}
		cuts := drawStops(keys)
		ours := scoreNoshow(keys, past, cuts)
		fmt.Fprintf(w, "\n### %s: %d keys, %d arrivals judged\n\n", src.name, len(keys), ours.judged)
		fmt.Fprintln(w, "| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |")
		fmt.Fprintln(w, "|---|---|---|---|---|---|")
		row := func(name string, r *result) {
			fmt.Fprintf(w, "| %s | %.2f | %d | %s | %s | %d of %d |\n", name, r.wrongPer1000(), r.justified, gaps(r.delay(0.5)), gaps(r.delay(0.9)), r.blind, stops)
		}
		row("**noshow**", ours)
		verdict := "better"
		for _, v := range rivals {
			k, r := tuned(v, ours.wrongPer1000(), keys, past, cuts)
			if r == nil {
				fmt.Fprintf(w, "| %s | never so few | | | | |\n", v.name)
				continue
			}
			row(strings.Replace(v.name, "k ", fmt.Sprintf("%.2f ", k), 1), r)
			switch d := ours.delay(0.5) - r.delay(0.5); {
			case d > margin:
				verdict = "worse"
			case d >= -margin && verdict == "better":
				verdict = "equal"
			}
		}
		verdicts[verdict] = append(verdicts[verdict], src.name)
		fmt.Fprintf(w, "\nnoshow is %s here.\n", verdict)
		if src.name == "pm25" || src.name == "ecb" {
			crowds = append(crowds, crowd(src.name, keys, past))
		}
	}
	fmt.Fprintf(w, "\n### In all\n\n")
	for _, v := range []string{"better", "equal", "worse"} {
		fmt.Fprintf(w, "- %s on %d data sets out of %d: %s\n", v, len(verdicts[v]), len(sources), cmp.Or(strings.Join(verdicts[v], ", "), "none"))
	}
	fmt.Fprintf(w, "\n## A quarter of the keys stop at once\n\nAll keys together, %d times each. Numbers are means over the draws, delays are over all keys that stopped.\n\n", draws)
	fmt.Fprintln(w, "| Data | Keys that stop | Found | Median delay | 9 in 10 within | Healthy keys accused | Separate alarms |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|")
	fmt.Fprint(w, strings.Join(crowds, ""))
	return nil
}

func gaps(d float64) string {
	if math.IsInf(d, 1) {
		return "never"
	}
	return fmt.Sprintf("%.2f gaps", d)
}

func crowd(name string, keys []keyed, past [][]*past) string {
	outs := make([]outage, draws)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i := range outs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			outs[i] = stopQuarter(keys, past, uint64(i))
		})
	}
	wg.Wait()
	var sum outage
	alarms := []float64{}
	for _, o := range outs {
		sum.stopped += o.stopped
		sum.found += o.found
		sum.delays = append(sum.delays, o.delays...)
		sum.accused += o.accused
		sum.healthy += o.healthy
		alarms = append(alarms, float64(o.alarms))
	}
	slices.Sort(alarms)
	r := result{delays: sum.delays, blind: sum.stopped - sum.found}
	return fmt.Sprintf("| %s | %.1f of %.1f | %.1f%% | %s | %s | %.2f of %.1f | %.0f (median), %.0f (worst) |\n", name,
		float64(sum.stopped)/draws, float64(sum.stopped+sum.healthy)/draws, 100*float64(sum.found)/float64(max(1, sum.stopped)),
		gaps(r.delay(0.5)), gaps(r.delay(0.9)), float64(sum.accused)/draws, float64(sum.healthy)/draws, alarms[len(alarms)/2], alarms[len(alarms)-1])
}
