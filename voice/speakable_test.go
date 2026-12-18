package voice

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSpeakable(t *testing.T) {
	thirty := strings.Repeat("x", 30)
	for _, tc := range []struct{ name, in, want string }{
		{"fenced code block", "Pozri sem:\n```go\nfmt.Println(1)\n```\nHotovo.", "Pozri sem: Hotovo."},
		{"tilde fence", "Pred\n~~~\nkód\n~~~\nPo", "Pred Po"},
		{"table lines", "Výsledky:\n| a | b |\n|---|---|\n| 1 | 2 |\nKoniec.", "Výsledky: Koniec."},
		{"bold", "Toto je **dôležité** a __tiež__.", "Toto je dôležité a tiež."},
		{"heading", "# Stav\n## Detail\nVšetko beží.", "Stav Detail Všetko beží."},
		{"list items", "- prvý\n* druhý\n1. tretí\n2) štvrtý", "prvý druhý tretí štvrtý"},
		{"link", "Pozri [plán](https://example.com/plan).", "Pozri plán."},
		{"bare url", "Stránka https://example.com/a?b=1 je hore.", "Stránka je hore."},
		{"url before a period", "Je to na https://example.com.", "Je to na."},
		{"short inline code", "Spusti `make test` teraz.", "Spusti make test teraz."},
		{"inline code of 30 characters", "Kľúč `" + thirty + "` platí.", "Kľúč " + thirty + " platí."},
		{"inline code over 30 characters", "Kľúč `" + thirty + "x` platí.", "Kľúč platí."},
		{"inline code with a slash", "Súbor `api/server.go` je zmenený.", "Súbor je zmenený."},
		{"indented code", "Príklad:\n    go test ./...\n\tmake\nKoniec.", "Príklad: Koniec."},
		{"whitespace collapses", "  Ahoj \n\n  svet\t ", "Ahoj svet"},
		{"only code", "```\nls\n```", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Speakable(tc.in); got != tc.want {
				t.Errorf("Speakable(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSpeakable_CutsLongTextAtSentenceEnd(t *testing.T) {
	const sentence = "Toto je krátka veta." // 20 characters, more bytes
	in := strings.TrimSpace(strings.Repeat(sentence+" ", 100))
	// 71 sentences and their spaces are 1490 characters; the 72nd would end at 1511.
	want := strings.TrimSpace(strings.Repeat(sentence+" ", 71))

	got := Speakable(in)
	if got != want {
		t.Errorf("cut to %d characters ending %q, want %d characters",
			utf8.RuneCountInString(got), got[max(0, len(got)-30):], utf8.RuneCountInString(want))
	}
}

func TestSpeakable_CutsLongTextWithoutSentenceEnd(t *testing.T) {
	got := Speakable(strings.Repeat("á", 1600))
	if n := utf8.RuneCountInString(got); n != 1500 {
		t.Errorf("length = %d characters, want 1500", n)
	}
}
