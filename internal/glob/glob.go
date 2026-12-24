// Package glob matches key names against Redis-style patterns: * any text, ? any byte, [a-z] and [^a-z] sets, \ to escape.
package glob

import "strings"

// Match reports whether the whole name matches the pattern. It never backtracks more than one star, so no pattern can make it slow.
func Match(pattern, name string) bool {
	p, n, star, mark := 0, 0, -1, 0
	for n < len(name) {
		if p < len(pattern) && pattern[p] == '*' {
			star, mark = p, n
			p++
			continue
		}
		if p < len(pattern) {
			if ok, next := one(pattern, p, name[n]); ok {
				p, n = next, n+1
				continue
			}
		}
		if star < 0 {
			return false
		}
		mark++
		p, n = star+1, mark
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}

// one matches a single byte against the element of the pattern at p and returns the position of the next element.
func one(pattern string, p int, c byte) (bool, int) {
	switch pattern[p] {
	case '?':
		return true, p + 1
	case '\\':
		if p+1 < len(pattern) {
			p++
		}
		return pattern[p] == c, p + 1
	case '[':
		end := p + 1
		not := end < len(pattern) && pattern[end] == '^'
		if not {
			end++
		}
		found := false
		for first := true; end < len(pattern) && (first || pattern[end] != ']'); first = false {
			if pattern[end] == '\\' && end+1 < len(pattern) {
				end++
			}
			lo, hi := pattern[end], pattern[end]
			if end+2 < len(pattern) && pattern[end+1] == '-' && pattern[end+2] != ']' {
				hi = pattern[end+2]
				end += 2
			}
			if lo > hi {
				lo, hi = hi, lo
			}
			found = found || c >= lo && c <= hi
			end++
		}
		if end == len(pattern) { // no closing bracket: an ordinary character
			return c == '[', p + 1
		}
		return found != not, end + 1
	}
	return pattern[p] == c, p + 1
}

// Literal reports whether the pattern has no special characters, so that it can only match itself.
func Literal(pattern string) bool { return !strings.ContainsAny(pattern, `*?[\`) }
