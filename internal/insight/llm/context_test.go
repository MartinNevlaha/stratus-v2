package llm

import "testing"

func TestScaleToContext_GrowsOnlyAboveBaseWindow(t *testing.T) {
	cases := []struct {
		name          string
		limit, window int
		want          int
	}{
		{"unknown window keeps the limit", 12000, 0, 12000},
		{"window below base keeps the limit", 12000, 8192, 12000},
		{"base window keeps the limit", 12000, BaseContextTokens, 12000},
		{"double window doubles the limit", 12000, 2 * BaseContextTokens, 24000},
		{"1M window grows 32 times", 12000, 1048576, 384000},
		{"negative window keeps the limit", 2000, -5, 2000},
		{"window above the maximum counts as the maximum", 16000, 1 << 60, 16000 * (MaxContextTokens / BaseContextTokens)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ScaleToContext(c.limit, c.window); got != c.want {
				t.Errorf("ScaleToContext(%d, %d) = %d, want %d", c.limit, c.window, got, c.want)
			}
		})
	}
}
