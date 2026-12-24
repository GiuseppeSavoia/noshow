package when

import (
	"math/rand/v2"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"90s": 90 * time.Second, "1h30m": 90 * time.Minute, "5d": 5 * Day, "2w": 2 * Week, "1.5h": 90 * time.Minute, "250ms": 250 * time.Millisecond, " 1D ": Day, "30m1h": 90 * time.Minute, "0.5d": 12 * time.Hour,
	} {
		if got, err := ParseDuration(s); err != nil || got != want {
			t.Errorf("%q: got %v, %v; want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "5", "h", "5 m", "-5m", "5y", "1h30", "0s", "0.1ms", "1e9d", "99999999d", "1..5h", "5mm", "∞", "NaNs", "infd"} {
		if got, err := ParseDuration(s); err == nil {
			t.Errorf("%q: got %v, want an error", s, got)
		}
	}
}

func TestShort(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0ms", 450 * time.Millisecond: "450ms", time.Second: "1s", 59*time.Second + 600*time.Millisecond: "1m", 61 * time.Second: "1m 1s", 59*time.Minute + 59*time.Second + 900*time.Millisecond: "1h", 90 * time.Minute: "1h 30m",
		25 * time.Hour: "1d 1h", 23*time.Hour + 59*time.Minute + 59*time.Second: "1d", 38 * Day: "38d", 38*Day + 29*time.Minute: "38d", 38*Day + 31*time.Minute: "38d 1h", -90 * time.Second: "-1m 30s",
	} {
		if got := Short(d); got != want {
			t.Errorf("%v: got %q, want %q", int64(d), got, want)
		}
	}
}

func TestCompactReadsBack(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		d := time.Duration(r.Int64N(int64(1)<<r.IntN(50)+1)).Round(time.Millisecond) + time.Millisecond
		if got, err := ParseDuration(Compact(d)); err != nil || got != d {
			t.Fatalf("%v became %q, then %v (%v)", d, Compact(d), got, err)
		}
		Short(d)
	}
}

func TestParseTime(t *testing.T) {
	rome := time.FixedZone("CET", 3600)
	want := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	for _, s := range []string{"2026-12-24T18:00:00Z", "2026-12-24T19:00:00+01:00", "2026-12-24T19:00:00", "2026-12-24 19:00", "1798135200", "1798135200000", "1798135200.0"} {
		if got, err := ParseTime(s, rome); err != nil || !got.Equal(want) {
			t.Errorf("%q: got %v, %v; want %v", s, got, err, want)
		}
	}
	if got, err := ParseTime("2026-12-24", rome); err != nil || !got.Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, rome)) {
		t.Errorf("a date alone: got %v, %v", got, err)
	}
	if got, _ := ParseTime("1798135200.25", rome); got.Nanosecond() != 250e6 {
		t.Errorf("fraction of a second: got %v", got)
	}
	for _, s := range []string{"", "tomorrow", "-5", "NaN", "Inf", "2026-13-01", "24/12/2026", "1e30", "0001-01-01"} {
		if got, err := ParseTime(s, rome); err == nil {
			t.Errorf("%q: got %v, want an error", s, got)
		}
	}
}
