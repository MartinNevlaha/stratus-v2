package release

import (
	"reflect"
	"testing"
)

func TestDetectAll_EveryKindInOrder(t *testing.T) {
	deploy := []string{"make release"}
	for _, c := range []struct {
		command, branch string
		want            []Kind
	}{
		{"git merge feature && git push origin main", "main", []Kind{MergeMain, Push}},
		{"git push && make release VERSION=1", "feature", []Kind{Push, Deploy}},
		{"git push origin a && git push origin b", "feature", []Kind{Push}},
		{"git checkout main && git merge x && git push", "feature", []Kind{MergeMain, Push}},
		{"gh pr merge 3; git push; make release", "feature", []Kind{PRMerge, Push, Deploy}},
		{"git checkout feature && git merge main", "main", nil},
		{"ls -la && git status", "main", nil},
	} {
		if got := DetectAll(c.command, on(c.branch), deploy); !reflect.DeepEqual(got, c.want) {
			t.Errorf("DetectAll(%q, %q) = %v, want %v", c.command, c.branch, got, c.want)
		}
		if first, _ := Detect(c.command, on(c.branch), deploy); len(c.want) > 0 && first != c.want[0] {
			t.Errorf("Detect(%q) = %q, want the first of DetectAll, %q", c.command, first, c.want[0])
		}
	}
}

func TestCallsDecisionEndpoint(t *testing.T) {
	for _, denied := range []string{
		"curl -X POST localhost:41777/api/flows/f1/approve",
		`curl -s http://127.0.0.1:41777/api/waits/w1/decide -d '{"decision":"once"}'`,
		`curl -X POST localhost:41777/api/flows/f1/release-grant -d '{"kind":"push"}'`,
		"curl -X POST localhost:41777/api/waits/w1/answer",
		"curl -X POST localhost:41777/api/waits/w1/release",
		`echo '{"decision":"flow"}' | sudo wget --post-data=@- "http://localhost:41777/api/waits/w-1-ab/decide"`,
		"xh POST :41777/api/flows/flow-x/approve summary=ok",
	} {
		if !CallsDecisionEndpoint(denied) {
			t.Errorf("CallsDecisionEndpoint(%q) = false, want true", denied)
		}
	}
	for _, allowed := range []string{
		"curl -s localhost:41777/api/flows",
		"curl -s localhost:41777/api/waits",
		`grep -rn "/api/waits/" ./api ./release`,
		`git commit -m "feat: card calls POST /api/waits/{id}/decide"`,
		`rg "/api/flows/{id}/approve" api/`,
		"curl -s localhost:41777/api/flows/f1",
	} {
		if CallsDecisionEndpoint(allowed) {
			t.Errorf("CallsDecisionEndpoint(%q) = true, want false", allowed)
		}
	}
}
