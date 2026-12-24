package glob

import (
	"path"
	"strings"
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*", "", true}, {"*", "anything:at all", true}, {"", "", true}, {"", "a", false}, {"prices:*", "prices:AAPL", true}, {"prices:*", "price:AAPL", false},
		{"*:mac", "backup:mac", true}, {"*:mac", "backup:macbook", false}, {"a*b*c", "axxbyybzzc", true}, {"a*b*c", "axxbyybzz", false}, {"h?llo", "hello", true}, {"h?llo", "hllo", false},
		{"h[ae]llo", "hallo", true}, {"h[^e]llo", "hello", false}, {"h[a-c]llo", "hbllo", true}, {"h[c-a]llo", "hbllo", true}, {`a\*b`, "a*b", true}, {`a\*b`, "axb", false}, {"[]]", "]", true}, {"[ab", "[ab", true},
		{"[^]]", "x", true}, {"[a-]", "-", true}, {`[\]]`, "]", true}, {`\`, `\`, true}, {"**a**", "bab", true}, {"a", "ab", false}, {"ab", "a", false},
	} {
		if got := Match(c.pattern, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v", c.pattern, c.name, got)
		}
	}
}

func TestNoPatternIsSlow(t *testing.T) {
	start := time.Now()
	Match(strings.Repeat("a*", 500)+"b", strings.Repeat("a", 5000))
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

// On patterns without sets and slashes, the standard library is the judge.
func FuzzMatch(f *testing.F) {
	f.Add("a*b?c", "axxbyc")
	f.Add("[a", "[a")
	f.Fuzz(func(t *testing.T, pattern, name string) {
		got := Match(pattern, name)
		if strings.ContainsAny(pattern+name, `[]/\`) || !ascii(pattern) || !ascii(name) {
			return
		}
		if want, err := path.Match(pattern, name); err == nil && got != want {
			t.Errorf("Match(%q, %q) = %v, path.Match says %v", pattern, name, got, want)
		}
	})
}

func ascii(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r > 126 || r == 0xFFFD }) < 0
}
