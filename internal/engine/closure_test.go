package engine

import (
	"fmt"
	"testing"
)

// TestClosure: offices close for the holidays. When they open again, noshow must still know what a weekend is.
func TestClosure(t *testing.T) {
	const monday = 1_767_571_200_000 // 2026-01-05
	for _, x := range []struct {
		name  string
		hours []int64 // of a working day
		step  int64
	}{{"daily at 3", []int64{3}, 0}, {"three times a day", []int64{8, 13, 18}, 0}, {"hourly in office hours", []int64{9, 10, 11, 12, 13, 14, 15, 16, 17}, 0}, {"every 5 min in office hours", nil, 5 * minute}} {
		for weeks := range int64(5) {
			e := New()
			var alarms []string
			opened := monday + (10+weeks)*week
			e.OnEvent = func(ev Event) {
				if ev.Missing && ev.At > monday+2*week {
					alarms = append(alarms, fmt.Sprintf("%s (%+d days)", Clock(ev.At), (ev.At-opened)/day))
				}
			}
			for d := range (10 + weeks + 5) * 7 {
				at := monday + d*day
				if d%7 >= 5 || at >= monday+10*week && at < opened {
					continue
				}
				var times []int64
				for _, h := range x.hours {
					times = append(times, at+h*hour)
				}
				for m := 9 * hour; x.step > 0 && m <= 18*hour; m += x.step {
					times = append(times, at+m)
				}
				for i, at := range times {
					at += (d*7919 + int64(i)*104729) % (2 * minute)
					e.Advance(at)
					e.Seen("job", at)
				}
			}
			want := min(1, int(weeks))
			if len(alarms) != want {
				t.Errorf("%s, closed for %d weeks: %d alarms, want %d: %v", x.name, weeks, len(alarms), want, alarms)
			}
		}
	}
}
