// Package when reads and writes durations and moments the way people type them: "90s", "1h30m", "5d", "2w", "2026-12-24", unix seconds.
package when

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	Day  = 24 * time.Hour
	Week = 7 * Day
	max  = 100 * 366 * Day // anything longer is a typing mistake
)

var units = []struct {
	name string
	size time.Duration
}{{"w", Week}, {"d", Day}, {"h", time.Hour}, {"m", time.Minute}, {"s", time.Second}, {"ms", time.Millisecond}}

// ParseDuration reads a positive duration: a sequence of numbers with a unit, largest unit first or not. There is no default unit: "5" is
// ambiguous, and an ambiguous deadline is worse than an error.
func ParseDuration(s string) (time.Duration, error) {
	bad := fmt.Errorf("invalid duration '%s' (try 90s, 5m, 1h30m, 5d or 2w)", clip(s))
	rest, total := strings.ToLower(strings.TrimSpace(s)), 0.0
	if rest == "" {
		return 0, bad
	}
	for rest != "" {
		n := 0
		for n < len(rest) && (rest[n] >= '0' && rest[n] <= '9' || rest[n] == '.') {
			n++
		}
		u := n
		for u < len(rest) && rest[u] >= 'a' && rest[u] <= 'z' {
			u++
		}
		v, err := strconv.ParseFloat(rest[:n], 64)
		size := unit(rest[n:u])
		if err != nil || size == 0 {
			return 0, bad
		}
		total += v * float64(size)
		rest = rest[u:]
	}
	if total < float64(time.Millisecond) || total > float64(max) {
		return 0, bad
	}
	return time.Duration(math.Round(total)), nil
}

func unit(name string) time.Duration {
	for _, u := range units {
		if u.name == name {
			return u.size
		}
	}
	return 0
}

// Short writes a duration with its two largest units, rounded: "3d 4h", "12m", "450ms".
func Short(d time.Duration) string {
	if d < 0 {
		return "-" + Short(-d)
	}
	if d < time.Second {
		return strconv.FormatInt(d.Round(time.Millisecond).Milliseconds(), 10) + "ms"
	}
	list := units[1:5] // weeks are for typing, not for reading: "38d" is clearer than "5w 3d"
	for i, u := range list {
		if d < u.size && i < len(list)-1 {
			continue
		}
		if i == len(list)-1 {
			if r := d.Round(time.Second); r < time.Minute {
				return strconv.FormatInt(int64(r/time.Second), 10) + "s"
			}
			return "1m"
		}
		small := list[i+1]
		d = d.Round(small.size)
		if i > 0 && d >= list[i-1].size { // 59m 59.9s is an hour
			return Short(d)
		}
		out := strconv.FormatInt(int64(d/u.size), 10) + u.name
		if rem := d % u.size / small.size; rem > 0 {
			out += " " + strconv.FormatInt(int64(rem), 10) + small.name
		}
		return out
	}
	panic("unreachable")
}

// Compact writes a duration that ParseDuration reads back exactly, to the millisecond.
func Compact(d time.Duration) string {
	d = d.Round(time.Millisecond)
	out := ""
	for _, u := range units[1:] {
		if n := d / u.size; n > 0 {
			out += strconv.FormatInt(int64(n), 10) + u.name
			d -= n * u.size
		}
	}
	if out == "" {
		return "0ms"
	}
	return out
}

var layouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"}

// ParseTime reads a moment: RFC 3339, a date with or without a time (taken in loc), or unix time in seconds or milliseconds.
func ParseTime(s string, loc *time.Location) (time.Time, error) {
	bad := fmt.Errorf("invalid time '%s' (try 2026-12-24T18:00:00Z, 2026-12-24 or unix seconds)", clip(s))
	s = strings.TrimSpace(s)
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return time.Time{}, bad
		}
		if v >= 1e11 { // seconds would be the year 5138: these are milliseconds
			v /= 1000
		}
		if v >= 1e11 {
			return time.Time{}, bad
		}
		sec, frac := math.Modf(v)
		return time.Unix(int64(sec), int64(math.Round(frac*1e3))*int64(time.Millisecond)), nil
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			if t.UnixMilli() < 0 || t.Year() > 5000 {
				return time.Time{}, bad
			}
			return t, nil
		}
	}
	return time.Time{}, bad
}

// ErrPast is returned by callers that need a moment still to come.
var ErrPast = errors.New("that moment is already past")

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}
