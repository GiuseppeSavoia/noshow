package engine

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CheckKey refuses the names that are mistakes, or that would be confused with something else.
func CheckKey(name string) error {
	bad := func(why string) error { return fmt.Errorf("invalid key '%s': %s", Clip(name), why) }
	switch {
	case name == "":
		return fmt.Errorf("invalid key: it is empty")
	case len(name) > 255:
		return bad("it is longer than 255 bytes")
	case !utf8.ValidString(name):
		return bad("it is not UTF-8")
	case strings.HasSuffix(name, ":"):
		return bad("it ends with ':', is a variable empty?")
	case strings.Contains(name, "*"):
		return bad("'*' is for patterns")
	case strings.EqualFold(name, "AT"):
		return bad("AT is followed by a time")
	case strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return bad("keys have no spaces")
	}
	return nil
}

// Clip shortens what a client sent, for an error message.
func Clip(s string) string {
	s = strings.ToValidUTF8(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s), "?")
	if n := 0; len(s) > 64 {
		for i := range s {
			if i > 61 {
				break
			}
			n = i
		}
		return s[:n] + "…"
	}
	return s
}
