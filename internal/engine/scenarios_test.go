package engine

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
	_ "time/tzdata"
)

// The situations that the rules were designed for, as streams of arrivals. The last three numbers are limits: false alarms per key in its
// first three weeks, false alarms per key and month after that, and hours between an arrival that does not come and the alarm (the median).
// They are a little above what was measured, so that a change which makes the rules worse is noticed.
type scenario struct {
	name                  string
	keys                  int
	times                 func(r *rand.Rand) []int64
	early, monthly, delay float64
}

var (
	rome, _    = time.LoadLocation("Europe/Rome")
	newYork, _ = time.LoadLocation("America/New_York")
	monday     = time.Date(2025, 3, 3, 0, 0, 0, 0, time.UTC).UnixMilli()
)

const (
	S = float64(second)
	M = float64(minute)
	H = float64(hour)
)

// around returns a duration of about the median, never negative, sometimes much longer.
func around(r *rand.Rand, median, sigma float64) int64 {
	return int64(median * math.Exp(sigma*r.NormFloat64()))
}

func noise(r *rand.Rand, sd float64) int64 { return int64(sd * r.NormFloat64()) }

// steps is a process that sleeps, works, and sleeps again: its delays add up.
func steps(start, length int64, gap func() int64) (list []int64) {
	for t := start; t < start+length; t += max(1, gap()) {
		list = append(list, t)
	}
	return list
}

// calendar is a crontab: f says what happens on each day.
func calendar(zone *time.Location, year, days int, f func(d time.Time, i int) []int64) (list []int64) {
	for i := range days {
		list = append(list, f(time.Date(year, 3, 2+i, 0, 0, 0, 0, zone), i)...)
	}
	slices.Sort(list)
	return slices.Compact(list)
}

func at(d time.Time, h, m int) int64 {
	return time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, d.Location()).UnixMilli()
}

func workday(d time.Time) bool { return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday }

// crontab is a job at one time of the day, on the days that pass the test.
func crontab(zone *time.Location, year, days, h, m int, on func(time.Time) bool, took float64) func(*rand.Rand) []int64 {
	return func(r *rand.Rand) []int64 {
		skip := r.IntN(7)
		return calendar(zone, year, days, func(d time.Time, i int) []int64 {
			if i < skip || !on(d) {
				return nil
			}
			return []int64{at(d, h, m) + around(r, took, 0.4)}
		})
	}
}

func always(time.Time) bool { return true }

func scenarios() []scenario {
	start := monday + 8*hour
	return []scenario{
		{"heartbeat every 10 s", 10, func(r *rand.Rand) []int64 {
			return steps(start+r.Int64N(hour), day, func() int64 { return 10*second + noise(r, .3*S) })
		}, 0.1, 0, 0.01},
		{"heartbeat every 5 min", 10, func(r *rand.Rand) []int64 {
			return steps(start+r.Int64N(hour), 40*day, func() int64 { return 5*minute + int64(r.ExpFloat64()*5*S) })
		}, 0, 0, 0.18},
		{"heartbeat every 5 min, 1% lost", 20, func(r *rand.Rand) []int64 {
			return steps(start+r.Int64N(hour), 40*day, func() int64 {
				g := 5*minute + int64(r.ExpFloat64()*5*S)
				for r.Float64() < .01 {
					g += 5 * minute
				}
				return g
			})
		}, 0.6, 0.6, 0.18},
		{"heartbeat every minute, stuck for 10 min once a day", 10, func(r *rand.Rand) []int64 {
			return steps(start+r.Int64N(hour), 40*day, func() int64 {
				g := minute + noise(r, S)
				if r.Float64() < 1.0/1440 {
					g += around(r, 10*M, .8)
				}
				return g
			})
		}, 12, 16, 0.4},
		{"every 15 min, 30% more or less", 10, func(r *rand.Rand) []int64 {
			return steps(start, 60*day, func() int64 { return int64(15 * M * (0.7 + 0.6*r.Float64())) })
		}, 0, 0.1, 0.6},
		{"cron every 5 min", 10, func(r *rand.Rand) []int64 {
			i := int64(-1)
			return steps(start, 40*day, func() int64 {
				i++
				return start + (i+1)*5*minute + around(r, 4*S, .6) - (start + i*5*minute + around(r, 4*S, .6))
			})
		}, 0, 0, 0.18},
		{"cron every hour, 3 min of work", 10, func(r *rand.Rand) []int64 {
			return calendar(time.UTC, 2024, 365, func(d time.Time, _ int) (l []int64) {
				for h := range 24 {
					l = append(l, at(d, h, 0)+around(r, 3*M, .5))
				}
				return l
			})
		}, 0, 0, 1.3},
		{"cron every 4 hours, local time", 10, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 730, func(d time.Time, _ int) (l []int64) {
				for h := 0; h < 24; h += 4 {
					l = append(l, at(d, h, 0)+around(r, 2*M, .5))
				}
				return l
			})
		}, 0, 0, 1.3},
		{"every night at 02:30, local time", 20, crontab(rome, 2022, 1100, 2, 30, always, 30*M), 0, 0, 2.6},
		{"weekdays at 18:00, local time", 20, crontab(rome, 2022, 1100, 18, 0, workday, 5*M), 0, 0, 2.5},
		{"weekdays at 18:00, 5 min before or after", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2022, 1100, func(d time.Time, _ int) []int64 {
				if !workday(d) {
					return nil
				}
				return []int64{at(d, 18, 0) + noise(r, 5*M)}
			})
		}, 0, 0, 2.6},
		{"Monday, Wednesday and Friday at 07:00", 20, crontab(rome, 2022, 1100, 7, 0, func(d time.Time) bool {
			return d.Weekday() == time.Monday || d.Weekday() == time.Wednesday || d.Weekday() == time.Friday
		}, 5*M), 0, 0, 5},
		{"every day at 09:00 and 17:00", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 400, func(d time.Time, _ int) []int64 {
				return []int64{at(d, 9, 0) + around(r, 5*M, .5), at(d, 17, 0) + around(r, 5*M, .5)}
			})
		}, 0, 0, 2.2},
		{"every day at 04:00 and 05:00", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 400, func(d time.Time, _ int) []int64 {
				return []int64{at(d, 4, 0) + around(r, 2*M, .5), at(d, 5, 0) + around(r, 2*M, .5)}
			})
		}, 0, 0, 26},
		{"weekdays at 08:00, 13:00 and 18:00", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 400, func(d time.Time, _ int) (l []int64) {
				for _, h := range []int{8, 13, 18} {
					if workday(d) {
						l = append(l, at(d, h, 0)+around(r, 5*M, .5))
					}
				}
				return l
			})
		}, 2, 0, 1.5},
		{"every Sunday at 03:30", 20, crontab(rome, 2018, 2500, 3, 30, func(d time.Time) bool { return d.Weekday() == time.Sunday }, 60*M), 0, 0, 18},
		{"every other Sunday", 20, crontab(rome, 2016, 3600, 3, 30, func(d time.Time) bool { return d.YearDay()/7%2 == 0 && d.Weekday() == time.Sunday }, 60*M), 0, 0.02, 60},
		{"the first of the month", 40, crontab(rome, 2010, 5400, 6, 0, func(d time.Time) bool { return d.Day() == 1 }, 60*M), 0, 0, 80},
		{"the 1st and the 15th", 40, crontab(rome, 2010, 5400, 6, 0, func(d time.Time) bool { return d.Day() == 1 || d.Day() == 15 }, 60*M), 0, 0, 120},
		{"the first Monday of the month", 40, crontab(rome, 2010, 5400, 9, 0, func(d time.Time) bool { return d.Day() <= 7 && d.Weekday() == time.Monday }, 60*M), 0, 0, 250},
		{"the last working day of the month", 40, crontab(rome, 2010, 5400, 18, 0, func(d time.Time) bool {
			n := d.AddDate(0, 0, 1)
			for !workday(n) {
				n = n.AddDate(0, 0, 1)
			}
			return workday(d) && n.Month() != d.Month()
		}, 60*M), 0, 0, 80},
		{"quarterly reports, 3 days more or less", 60, func(r *rand.Rand) (l []int64) {
			for y := 2006; y < 2026; y++ {
				for _, d := range [][2]int{{2, 26}, {5, 6}, {8, 5}, {11, 4}} {
					l = append(l, time.Date(y, time.Month(d[0]), d[1], 12, 0, 0, 0, time.UTC).UnixMilli()+noise(r, 36*H))
				}
			}
			return l
		}, 0, 0.001, 300},
		{"every 5 min in office hours", 10, func(r *rand.Rand) []int64 {
			return calendar(rome, 2024, 300, func(d time.Time, _ int) []int64 {
				if !workday(d) {
					return nil
				}
				from, to := at(d, 9, 0)+noise(r, 10*M), at(d, 17, 30)+noise(r, 30*M)
				return steps(from, to-from, func() int64 { return 5*minute + int64(r.ExpFloat64()*3*S) })
			})
		}, 3, 1.2, 0.18},
		{"every minute, off from 23 to 6", 6, func(r *rand.Rand) []int64 {
			return calendar(rome, 2024, 90, func(d time.Time, _ int) []int64 {
				from, to := at(d, 6, 0)+noise(r, 20*M), at(d, 23, 0)+noise(r, 20*M)
				return steps(from, to-from, func() int64 { return minute + noise(r, S) })
			})
		}, 2, 0.5, 0.04},
		{"every minute while the market is open", 6, func(r *rand.Rand) []int64 {
			return calendar(newYork, 2024, 120, func(d time.Time, _ int) (l []int64) {
				for m := range 390 {
					if workday(d) {
						l = append(l, at(d, 9, 30)+int64(m)*minute+int64(r.ExpFloat64()*2*S))
					}
				}
				return l
			})
		}, 2, 0, 0.04},
		{"every hour in office hours", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 500, func(d time.Time, _ int) (l []int64) {
				for h := 9; h <= 17 && workday(d); h++ {
					l = append(l, at(d, h, 0)+around(r, 2*M, .5))
				}
				return l
			})
		}, 3, 0, 1.4},
		{"500 rows in 2 seconds, every day", 10, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 300, func(d time.Time, _ int) (l []int64) {
				t := at(d, 4, 0) + around(r, 5*M, .5)
				for range 500 {
					l = append(l, t)
					t += 1 + r.Int64N(7)
				}
				return l
			})
		}, 0, 0, 27},
		{"every day, at the start and at the end", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 400, func(d time.Time, _ int) []int64 {
				t := at(d, 4, 0) + around(r, M, .5)
				return []int64{t, t + around(r, 40*M, .3)}
			})
		}, 0, 0, 26},
		{"every hour, one time in five twice", 10, func(r *rand.Rand) []int64 {
			return calendar(time.UTC, 2024, 180, func(d time.Time, _ int) (l []int64) {
				for h := range 24 {
					t := at(d, h, 0) + around(r, M, .5)
					if l = append(l, t); r.Float64() < .2 {
						l = append(l, t+100+r.Int64N(5000))
					}
				}
				return l
			})
		}, 0, 0, 1.4},
		{"at random, 6 times an hour", 10, func(r *rand.Rand) []int64 {
			return steps(start, 60*day, func() int64 { return int64(r.ExpFloat64() * 10 * M) })
		}, 5, 5, 2.4},
		{"orders: 10 an hour from 8 to 22, none at night", 10, func(r *rand.Rand) []int64 {
			return calendar(rome, 2024, 120, func(d time.Time, _ int) []int64 {
				return steps(at(d, 8, 0)+int64(r.ExpFloat64()*6*M), 14*hour, func() int64 { return int64(r.ExpFloat64() * 6 * M) })
			})
		}, 6, 5, 1.6},
		{"about every hour, but very unevenly", 20, func(r *rand.Rand) []int64 {
			return steps(start, 180*day, func() int64 { return around(r, H, 1) })
		}, 4, 5, 20},
		{"a person, on weekdays, at any time from 8 to 20", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 700, func(d time.Time, _ int) []int64 {
				if !workday(d) {
					return nil
				}
				return []int64{at(d, 8, 0) + r.Int64N(12*hour)}
			})
		}, 0.6, 0.6, 16},
		{"every 3 days", 20, func(r *rand.Rand) []int64 {
			return steps(start, 900*day, func() int64 { return 3*day + noise(r, 20*M) })
		}, 0, 0, 7.5},
		{"every 36 hours", 20, func(r *rand.Rand) []int64 {
			return steps(start, 700*day, func() int64 { return 36*hour + noise(r, 5*M) })
		}, 0, 0, 3.8},
		{"four days on, four days off", 20, func(r *rand.Rand) []int64 {
			return calendar(rome, 2023, 700, func(d time.Time, i int) []int64 {
				if i%8 >= 4 {
					return nil
				}
				return []int64{at(d, 8, 0) + around(r, 5*M, .5)}
			})
		}, 3, 0.1, 280},
		{"slower and slower, by 1% each time", 10, func(r *rand.Rand) []int64 {
			g := H
			return steps(start, 400*day, func() int64 { g *= 1.01; return int64(g) + noise(r, g/100) })
		}, 0, 0, 2},
	}
}

func quantile(x []float64, p float64) float64 {
	if len(x) == 0 {
		return math.NaN()
	}
	s := slices.Sorted(slices.Values(x))
	return s[int(p*float64(len(s)-1)+0.5)]
}

func TestScenarios(t *testing.T) {
	for _, sc := range scenarios() {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			early, later, months := 0, 0, 0.0
			var delay []float64
			for n := range sc.keys {
				times := sc.times(rand.New(rand.NewPCG(uint64(n), 7)))
				grown := times[0] + 21*day
				months += float64(max(0, times[len(times)-1]-grown)) / float64(30*day)
				e := New()
				e.OnEvent = func(ev Event) {
					switch {
					case !ev.Missing:
					case ev.At < grown:
						early++
					default:
						later++
					}
				}
				for i, at := range times {
					e.Advance(at)
					e.Seen("key", at)
					if limit := e.Limit("key"); i > 20 && i+1 < len(times) && limit >= times[i+1] {
						delay = append(delay, float64(limit-times[i+1])/H)
					}
				}
			}
			e, m, d := float64(early)/float64(sc.keys), float64(later)/max(months, 1), quantile(delay, .5)
			line := fmt.Sprintf("false alarms: %.2f per key in the first three weeks, then %.3f a month; noticed after %.2f h", e, m, d)
			t.Log(line)
			if e > sc.early || m > sc.monthly || d > sc.delay || len(delay) == 0 {
				t.Errorf("%s; the limits are %v, %v and %v", line, sc.early, sc.monthly, sc.delay)
			}
		})
	}
}
