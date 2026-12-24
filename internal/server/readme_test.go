package server

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/golden"
	"github.com/GiuseppeSavoia/noshow/internal/resp"
)

// TestReadme lives through the autumn of the example, with forty sensors of which three stop on the last morning, and then asks what the
// README asks.
func TestReadme(t *testing.T) {
	type arrival struct {
		at  time.Time
		key string
	}
	var list []arrival
	f, err := os.Open("../../examples/backups.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		at, key, _ := strings.Cut(lines.Text(), ",")
		if at, err := time.Parse(time.RFC3339, at); err == nil {
			list = append(list, arrival{at, key})
		}
	}
	morning := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	for h := 200; h >= 0; h-- {
		for i := range 40 {
			if silent := i == 7 || i == 12 || i == 31; silent && h < 5 {
				continue
			}
			at := morning.Add(-time.Duration(h) * time.Hour).Add(-time.Duration(3540-i*20-h%7) * time.Second)
			list = append(list, arrival{at, fmt.Sprintf("sensor:%02d", i+1)})
		}
	}
	for i := 1; i < len(list); i++ { // sorted by time; the sensors come last
		for j := i; j > 0 && list[j].at.Before(list[j-1].at); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	b := newBench(t, Config{})
	b.now = list[0].at
	b.fs = memory{}
	b.restart(Config{Path: "db", clock: func() time.Time { return b.now }})
	for _, a := range list {
		b.wait(a.at.Sub(b.now))
		b.ask("SEEN " + a.key)
	}
	b.wait(morning.Sub(b.now))
	golden.Check(t, "../../README.md", "server", func(command string) string {
		args, err := resp.Split(command)
		if err != nil {
			t.Fatal(err)
		}
		b.s.requests <- request{from: b.c, at: b.s.pulse.beat(), args: args}
		b.settle()
		var out strings.Builder
		for _, x := range b.c.items {
			if _, done := x.(answered); !done {
				resp.Print(&out, x)
			}
		}
		b.c.items = nil
		return out.String()
	})
}
