package flow

import (
	"strings"
	"unicode"
)

const (
	slugFrom   = "áäčďéěíĺľňóôŕřšťúůýžÁÄČĎÉĚÍĹĽŇÓÔŔŘŠŤÚŮÝŽ"
	slugTo     = "aacdeeillnoorrstuuyzaacdeeillnoorrstuuyz"
	maxSlugLen = 60
)

// slugFold maps Slovak and Czech letters with diacritics to plain lowercase.
var slugFold = func() map[rune]rune {
	from, to := []rune(slugFrom), []rune(slugTo)
	m := make(map[rune]rune, len(from))
	for i, r := range from {
		m[r] = to[i]
	}
	return m
}()

// Slug turns a title into a lowercase ASCII id part: Slovak and Czech
// diacritics are folded, every other run of characters outside [a-z0-9]
// becomes one "-", and the result is at most 60 bytes. An empty result is
// "flow".
func Slug(title string) string {
	var b strings.Builder
	gap := false
	for _, r := range title {
		if f, ok := slugFold[r]; ok {
			r = f
		} else {
			r = unicode.ToLower(r)
		}
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			gap = true
			continue
		}
		if gap && b.Len() > 0 {
			b.WriteByte('-')
		}
		gap = false
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) > maxSlugLen {
		s = strings.TrimRight(s[:maxSlugLen], "-")
	}
	if s == "" {
		return "flow"
	}
	return s
}
