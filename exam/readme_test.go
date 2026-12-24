package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestReadme: the numbers in the README are those of the exam.
func TestReadme(t *testing.T) {
	results, err := os.ReadFile("RESULTS.md")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	cells := func(line string) (out []string) {
		for _, c := range strings.Split(strings.Trim(line, "|"), "|") {
			out = append(out, strings.TrimSpace(c))
		}
		return out
	}
	rows := 0
	for _, section := range strings.Split(string(results), "\n### ")[1:] {
		name, body, _ := strings.Cut(section, ":")
		if !slices.ContainsFunc(sources, func(s source) bool { return s.name == name }) {
			continue // the summary
		}
		var want []string
		for line := range strings.Lines(body) {
			if c := cells(line); len(c) > 5 && (strings.HasSuffix(c[3], " gaps") || c[3] == "never") {
				if len(want) == 0 {
					want = append(want, c[1])
				}
				want = append(want, strings.TrimSuffix(c[3], " gaps"))
			}
			if verdict, ok := strings.CutPrefix(line, "noshow is "); ok {
				want = append(want, strings.TrimSuffix(verdict, " here.\n"))
			}
		}
		rows++
		row := strings.Join(want, " | ") + " |"
		found := false
		for line := range strings.Lines(string(readme)) {
			found = found || strings.Contains(line, "(`"+name+"`)") && strings.HasSuffix(strings.TrimSpace(line), row)
		}
		if !found {
			t.Errorf("the README should say of %s: %s", name, row)
		}
	}
	if rows != len(sources) {
		t.Errorf("%d data sets in the results, want %d", rows, len(sources))
	}
}
