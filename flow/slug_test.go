package flow

import (
	"strings"
	"testing"
)

func TestSlug_FoldsSlovak(t *testing.T) {
	cases := map[string]string{
		"Oprava písma v termináli!": "oprava-pisma-v-terminali",
		"Ľadový čaj, ťava":          "ladovy-caj-tava",
		"":                          "flow",
		"ŽLTÝ KÔŇ ŘEŽE ĎÁBLA":       "zlty-kon-reze-dabla",
		"  --Úvod ů ä ĺ ŕ ě--  ":    "uvod-u-a-l-r-e",
		"!!!":                       "flow",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlug_CapsLengthWithoutTrailingDash(t *testing.T) {
	got := Slug(strings.Repeat("a", 59) + " bcd")
	if got != strings.Repeat("a", 59) {
		t.Fatalf("Slug = %q (%d bytes)", got, len(got))
	}
	if got := Slug(strings.Repeat("ab ", 40)); len(got) > 60 || strings.HasSuffix(got, "-") {
		t.Fatalf("Slug = %q (%d bytes)", got, len(got))
	}
}
