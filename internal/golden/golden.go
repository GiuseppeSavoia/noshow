// Package golden checks that the examples in the documentation are true. A block that follows the comment <!-- golden: NAME --> is a terminal
// session: every line that begins with "$ noshow " is run again, and what follows must be exactly what comes out.
package golden

import (
	"os"
	"strings"
	"testing"
)

// Check runs the commands of every block with the given name. With UPDATE=1 in the environment, it corrects the file instead.
func Check(t *testing.T, path, name string, run func(command string) string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	marker, open, end := "<!-- golden: "+name+" -->\n", "```console\n", "```\n"
	rest, out, blocks := string(data), "", 0
	for {
		before, after, found := strings.Cut(rest, marker+open)
		out += before
		if !found {
			break
		}
		block, tail, _ := strings.Cut(after, end)
		out += marker + open + session(block, run) + end
		rest = tail
		blocks++
	}
	if blocks == 0 {
		t.Fatalf("%s has no block called %s", path, name)
	}
	if out == string(data) {
		return
	}
	if os.Getenv("UPDATE") != "" {
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	a, b := strings.Split(string(data), "\n"), strings.Split(out, "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			t.Fatalf("%s, line %d says\n%s\nbut it should be\n%s\n(UPDATE=1 go test corrects it)", path, i+1, a[i], b[i])
		}
	}
	t.Fatalf("%s is out of date: UPDATE=1 go test corrects it", path)
}

func session(block string, run func(string) string) string {
	var out strings.Builder
	skip := false // the old output of a command that was run
	for line := range strings.Lines(block) {
		if !strings.HasPrefix(line, "$ ") && skip {
			continue
		}
		out.WriteString(line)
		command, _, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "  #")
		if command, skip = strings.CutPrefix(command, "$ noshow "); skip {
			out.WriteString(run(command))
		}
	}
	return out.String()
}
