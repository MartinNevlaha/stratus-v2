package shellcmd

import "testing"

func TestCallsDecisionEndpoint(t *testing.T) {
	for _, denied := range []string{
		"curl -X POST localhost:41777/api/flows/f1/approve",
		"curl -X POST localhost:41777/api/waits/w1/answer",
		"curl -X POST localhost:41777/api/waits/w1/release",
		`echo '{"answers":{}}' | sudo wget --post-data=@- "http://localhost:41777/api/waits/w-1-ab/answer"`,
		"xh POST :41777/api/flows/flow-x/approve summary=ok",
	} {
		if !CallsDecisionEndpoint(denied) {
			t.Errorf("CallsDecisionEndpoint(%q) = false, want true", denied)
		}
	}
	for _, allowed := range []string{
		"curl -s localhost:41777/api/flows",
		"curl -s localhost:41777/api/waits",
		`grep -rn "/api/waits/" ./api ./shellcmd`,
		`git commit -m "feat: card calls POST /api/waits/{id}/answer"`,
		`rg "/api/flows/{id}/approve" api/`,
		"curl -s localhost:41777/api/flows/f1",
	} {
		if CallsDecisionEndpoint(allowed) {
			t.Errorf("CallsDecisionEndpoint(%q) = true, want false", allowed)
		}
	}
}

// TestCallsDecisionEndpoint_MentionIsNotACall: text that only mentions a call, in a heredoc or
// an echo, runs no HTTP client.
func TestCallsDecisionEndpoint_MentionIsNotACall(t *testing.T) {
	for _, cmd := range []string{
		"git commit -F - <<'EOF'\nSee curl -X POST http://localhost:41777/api/flows/f1/approve\nEOF",
		`echo "curl http://localhost:41777/api/flows/f1/approve"`,
	} {
		if CallsDecisionEndpoint(cmd) {
			t.Errorf("CallsDecisionEndpoint(%q) = true, want false", cmd)
		}
	}
}

func TestCallsDecisionEndpoint_UnterminatedInputDoesNotPanic(t *testing.T) {
	for _, cmd := range []string{
		"echo `", `echo "`, `echo '`, "echo \"$(echo `)\"", `echo "$(`,
		"git push `", `git push "`, "x=`git push", `OUT="$(git push 2>&1`, "gh pr merge 3 '",
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("CallsDecisionEndpoint(%q) panicked: %v", cmd, r)
				}
			}()
			_ = CallsDecisionEndpoint(cmd)
		}()
	}
}

func FuzzCallsDecisionEndpoint_NoPanic(f *testing.F) {
	for _, seed := range []string{
		"git commit -m \"$(cat <<'EOF'\nx\" (y)\nEOF\n)\" && git push",
		"echo `", `echo "$(`, "x=$((1<<3)) <<< \"a\"", `cd "$(dirname "$0")" && git merge x`, "a\\",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		CallsDecisionEndpoint(cmd)
	})
}
