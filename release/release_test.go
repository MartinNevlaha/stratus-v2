package release

import (
	"reflect"
	"testing"
)

// on is a BranchOf for a command whose directories all have branch b checked out.
func on(b string) BranchOf { return func(string) string { return b } }

func TestDetect_Push(t *testing.T) {
	for _, cmd := range []string{
		"git push",
		"git -C ../x push origin HEAD",
		"git -c user.name=x --no-pager push",
		"FOO=1 git push",
		"make test && git push",
		"git status\ngit push origin main",
		"git push || true",
		"(git push)",
		"if true; then git push; fi",
		"sleep 1 & git push",
	} {
		if kind, seg := Detect(cmd, on("feature"), nil); kind != Push || seg == "" {
			t.Errorf("Detect(%q) = %q, %q; want push and a segment", cmd, kind, seg)
		}
	}
}

func TestDetect_ReturnsMatchingSegment(t *testing.T) {
	kind, seg := Detect("make test && git push origin HEAD; echo done", on("feature"), nil)
	if kind != Push || seg != "git push origin HEAD" {
		t.Fatalf("Detect = %q, %q; want push, %q", kind, seg, "git push origin HEAD")
	}
}

func TestDetect_NotRelease(t *testing.T) {
	for _, cmd := range []string{
		`echo "git push"`,
		`echo 'a && git push'`,
		"git log --grep push",
		`grep -r "gh pr merge" .`,
		"git merge-base a b",
		"git merge --abort",
		"git merge --continue",
		"git status # git push",
		"git commit -m 'x'",
		"git pull",
		"gh pr view 3",
		"",
	} {
		if kind, seg := Detect(cmd, on("main"), nil); kind != "" || seg != "" {
			t.Errorf("Detect(%q) = %q, %q; want none", cmd, kind, seg)
		}
	}
}

func TestDetect_MergeMain(t *testing.T) {
	if kind, _ := Detect("git merge feature", on("main"), nil); kind != MergeMain {
		t.Errorf("on main: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git merge --no-ff feature", on("master"), nil); kind != MergeMain {
		t.Errorf("on master: kind = %q, want merge-main", kind)
	}
	if kind, seg := Detect("git merge main", on("feature"), nil); kind != "" || seg != "" {
		t.Errorf("merging main into a feature branch: %q, %q; want none", kind, seg)
	}
	if kind, _ := Detect("git checkout main && git merge feature", on("feature"), nil); kind != MergeMain {
		t.Errorf("checkout main then merge: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git switch master; git merge feature", on("feature"), nil); kind != MergeMain {
		t.Errorf("switch master then merge: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git checkout main && git checkout feature && git merge x", on("feature"), nil); kind != "" {
		t.Errorf("back on feature: kind = %q, want none", kind)
	}
	if kind, _ := Detect("git merge feature", on(""), nil); kind != "" {
		t.Errorf("unknown branch: kind = %q, want none", kind)
	}
}

func TestDetect_PRMerge(t *testing.T) {
	for _, cmd := range []string{"gh pr merge 12", "gh pr merge --squash", "gh -R o/r pr merge 3", "make x && gh pr merge"} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != PRMerge {
			t.Errorf("Detect(%q) = %q, want pr-merge", cmd, kind)
		}
	}
}

func TestDetect_DeployPrefix(t *testing.T) {
	deploy := []string{"make release", "./deploy.sh"}
	for _, cmd := range []string{"make release VERSION=1.2.3", "make release", "FOO=1 ./deploy.sh prod", "make test && make release"} {
		if kind, _ := Detect(cmd, on("feature"), deploy); kind != Deploy {
			t.Errorf("Detect(%q) = %q, want deploy", cmd, kind)
		}
	}
	for _, cmd := range []string{"make releases", "make  test", "echo make release", "./deploy.sh.bak"} {
		if kind, _ := Detect(cmd, on("feature"), deploy); kind != "" {
			t.Errorf("Detect(%q) = %q, want none", cmd, kind)
		}
	}
	if kind, _ := Detect("make release", on("feature"), nil); kind != "" {
		t.Errorf("no deploy entries: kind = %q, want none", kind)
	}
}

func TestDetect_HeredocBodyIgnored(t *testing.T) {
	cmd := "cat > notes.md <<'EOF'\ngit push\ngh pr merge 3\nEOF\necho ok"
	if kind, seg := Detect(cmd, on("main"), nil); kind != "" {
		t.Fatalf("heredoc body: %q, %q; want none", kind, seg)
	}
	cmd = "cat <<EOF\nmake release\nEOF\ngit push"
	if kind, _ := Detect(cmd, on("feature"), []string{"make release"}); kind != Push {
		t.Fatalf("command after the heredoc: kind = %q, want push", kind)
	}
}

func TestKind_Label(t *testing.T) {
	for k, want := range map[Kind]string{
		Push: "push", MergeMain: "zlúčenie do hlavnej vetvy", PRMerge: "zlúčenie PR", Deploy: "nasadenie",
	} {
		if got := k.Label(); got != want {
			t.Errorf("%q.Label() = %q, want %q", k, got, want)
		}
	}
}

func TestDetect_HereStringAndShiftAreNotHeredocs(t *testing.T) {
	for _, cmd := range []string{"cat <<< \"hi\"\ngit push", "x=$((1<<3))\ngit push", "echo $(( 1 << 3 ))\ngit push"} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != Push {
			t.Errorf("Detect(%q) = %q, want push", cmd, kind)
		}
	}
	if kind, seg := Detect("cat <<EOF\ngit push\nEOF", on("feature"), nil); kind != "" {
		t.Errorf("real heredoc body: %q, %q; want none", kind, seg)
	}
}

func TestDetect_KeywordsAndWrappers(t *testing.T) {
	for _, cmd := range []string{
		"if git push; then echo ok; fi", "while ! git push; do sleep 1; done", "until git push; do :; done",
		"if x; then :; elif git push; then :; fi",
		"timeout 60 git push", "timeout -s KILL 60 git push", "sudo -u me git push", "sudo git push",
		"env GIT_SSH_COMMAND=x git push", "env -u FOO BAR=1 git push", "command git push", "nohup git push",
		"time git push", "/usr/bin/git push", "sudo /usr/bin/git -C x push",
	} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != Push {
			t.Errorf("Detect(%q) = %q, want push", cmd, kind)
		}
	}
	if kind, _ := Detect("sudo -u me gh pr merge 3", on("feature"), nil); kind != PRMerge {
		t.Errorf("sudo gh pr merge: kind = %q, want pr-merge", kind)
	}
	if kind, _ := Detect("timeout 60 make release", on("feature"), []string{"make release"}); kind != Deploy {
		t.Errorf("timeout make release: kind = %q, want deploy", kind)
	}
	for _, cmd := range []string{"timeout 60 git status", "sudo echo git push", "env FOO=1 make test"} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != "" {
			t.Errorf("Detect(%q) = %q, want none", cmd, kind)
		}
	}
}

// at is a BranchOf that looks the directory up in branches.
func at(branches map[string]string) BranchOf {
	return func(dir string) string { return branches[dir] }
}

func TestDetect_MergeMainFromAnotherCheckout(t *testing.T) {
	// The command runs in a feature worktree; /src/main and ../main are the main checkout.
	branchOf := at(map[string]string{".": "feature", "/src/main": "main", "/src/wt": "feature", "../main": "main",
		"~/main": "main", "/src/main/web": "main"})
	for cmd, want := range map[string]Kind{
		"cd /src/main && git merge feature":                             MergeMain,
		"git -C /src/main merge feature":                                MergeMain,
		"git -C /src/wt merge x":                                        "",
		"cd ../main; git merge feature":                                 MergeMain,
		"git -C ../main merge feature":                                  MergeMain,
		"cd ~/main && git merge feature":                                MergeMain,
		"cd /src/main && git -C web merge feature":                      MergeMain,
		"cd /src && git -C main merge feature":                          MergeMain,
		"cd /src/main && cd /src/wt && git merge x":                     "",
		"cd /src/main && git -C /src/wt merge x":                        "",
		"git -C /src/wt checkout main && git -C /src/wt merge x":        MergeMain,
		"git -C /src/wt checkout main && git merge x":                   "",
		"git -C /src/main checkout feature && git -C /src/main merge x": "",
		"cd /src/main && git merge --abort":                             "",
		"cd /src/main":                                                  "",
		`cd "$OTHER" && git merge x`:                                    "",
	} {
		if kind, _ := Detect(cmd, branchOf, nil); kind != want {
			t.Errorf("Detect(%q) = %q, want %q", cmd, kind, want)
		}
	}
	onMain := at(map[string]string{".": "main"})
	if kind, _ := Detect(`cd "$(git rev-parse --show-toplevel)" && git merge feature`, onMain, nil); kind != MergeMain {
		t.Errorf("cd to a computed directory: kind = %q, want merge-main judged where the command runs", kind)
	}
}

func TestDetectAll_SubshellAndCdDash(t *testing.T) {
	mergesIntoMain := func(cmd string, branchOf BranchOf) bool {
		for _, k := range DetectAll(cmd, branchOf, nil) {
			if k == MergeMain {
				return true
			}
		}
		return false
	}
	// The command runs on main; /feat is a feature checkout.
	onMain := at(map[string]string{".": "main", "/feat": "feature"})
	for cmd, want := range map[string]bool{
		"(cd /feat && git status) && git merge feature": true,
		"cd /feat && cd - && git merge feature":         true,
		"x=$(cd /feat && pwd) && git merge feature":     true,
		"cd /feat && cd && git merge feature":           true,
		`cd /feat && cd "$OLDPWD" && git merge feature`: true,
		"cd /feat | true; git merge feature":            true,
		"cd /feat & git merge feature":                  true,
		"pushd /feat && popd && git merge feature":      true,
		"cd /feat && git merge x":                       false,
		"(cd /feat && git merge x)":                     true, // a subshell ran: any main directory counts
	} {
		if got := mergesIntoMain(cmd, onMain); got != want {
			t.Errorf("on main: DetectAll(%q) has merge-main = %v, want %v", cmd, got, want)
		}
	}
	// The command runs on a feature branch; /src/main and ~/main are the main checkout.
	onFeature := at(map[string]string{".": "feature", "/feat": "feature", "/src/main": "main", "~/main": "main", "../main": "main"})
	for cmd, want := range map[string]bool{
		`git checkout main && git -C "$PWD" merge feature`:         true,
		`git checkout main && git -C "${PWD}" merge feature`:       true,
		`git -C "$X" checkout main && git merge feature`:           true,
		`cd "$HOME/main" && git merge feature`:                     true,
		`git -C "${PWD}/../main" merge feature`:                    true,
		"pushd /src/main && git merge feature":                     true,
		"(cd /src/main && git status) && git merge x":              true, // conservative: a tracked directory is on main
		"(cd /feat && git status) && git merge x":                  false,
		`cd "$OTHER" && git merge x`:                               false,
		"git checkout main && git checkout feature && git merge x": false,
	} {
		if got := mergesIntoMain(cmd, onFeature); got != want {
			t.Errorf("on feature: DetectAll(%q) has merge-main = %v, want %v", cmd, got, want)
		}
	}
	if got := Segments("(cd /feat && git status) && git merge feature", onMain, nil); !reflect.DeepEqual(got, []string{"git merge feature"}) {
		t.Errorf("Segments = %q, want only the merge", got)
	}
}

func TestDetectAll_ProjectRootVariableCd(t *testing.T) {
	hasMergeMain := func(cmd string, branchOf BranchOf) bool {
		for _, k := range DetectAll(cmd, branchOf, nil) {
			if k == MergeMain {
				return true
			}
		}
		return false
	}
	// The coordinator runs in its worktree on flow/f1; /src/shop is the project root.
	inWorktree := at(map[string]string{".": "flow/f1", "/src/shop": "main", "/src/shop/web": "main", "/src/wt": "flow/f1"})
	commands := []string{
		`cd "$STRATUS_PROJECT_ROOT" && git merge flow/f1`,
		`cd ${STRATUS_PROJECT_ROOT} && git merge flow/f1`,
		`cd "${STRATUS_PROJECT_ROOT}/web" && git merge flow/f1`,
		`git -C "$STRATUS_PROJECT_ROOT" merge flow/f1`,
		`cd "$CLAUDE_PROJECT_DIR" && git merge flow/f1`,
		`git -C ${CLAUDE_PROJECT_DIR} merge flow/f1`,
	}

	t.Setenv("STRATUS_PROJECT_ROOT", "/src/shop")
	t.Setenv("CLAUDE_PROJECT_DIR", "/src/shop")
	for _, cmd := range commands {
		if !hasMergeMain(cmd, inWorktree) {
			t.Errorf("root on main: DetectAll(%q) has no merge-main", cmd)
		}
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "/src/wt")
	if hasMergeMain(`cd "$CLAUDE_PROJECT_DIR" && git merge x`, inWorktree) {
		t.Errorf("CLAUDE_PROJECT_DIR is the worktree: a merge there is not merge-main")
	}

	// Unset, or not an absolute path: an unknown cd, judged by the unsure rule.
	for _, value := range []string{"", "relative/dir"} {
		t.Setenv("STRATUS_PROJECT_ROOT", value)
		t.Setenv("CLAUDE_PROJECT_DIR", value)
		for _, cmd := range commands {
			if hasMergeMain(cmd, inWorktree) {
				t.Errorf("variables %q, cwd on flow/f1: DetectAll(%q) has merge-main, want none", value, cmd)
			}
			if !hasMergeMain(cmd, at(map[string]string{".": "main"})) {
				t.Errorf("variables %q, cwd on main: DetectAll(%q) has no merge-main", value, cmd)
			}
		}
	}
}

// A directory the command computes itself (a command substitution, or a variable the command
// assigns) cannot be followed: a merge there counts as merge-main, so it is asked about. This
// is how superpowers:finishing-a-development-branch merges from a worktree.
func TestDetectAll_MergeInAComputedDirectory(t *testing.T) {
	hasMergeMain := func(cmd string, branchOf BranchOf) bool {
		for _, k := range DetectAll(cmd, branchOf, nil) {
			if k == MergeMain {
				return true
			}
		}
		return false
	}
	// The coordinator runs in its worktree on flow/f1; /src/shop is the main checkout.
	inWorktree := at(map[string]string{".": "flow/f1", "/src/shop": "main", "/src/wt": "flow/f1"})
	const mainRoot = `MAIN_ROOT=$(git -C "$(git rev-parse --git-common-dir)/.." rev-parse --show-toplevel); `
	for cmd, want := range map[string]bool{
		mainRoot + `cd "$MAIN_ROOT" && git merge flow/f1`:                                                      true,
		mainRoot + `git -C "$MAIN_ROOT" merge flow/f1`:                                                         true,
		mainRoot + `cd "$MAIN_ROOT" && git checkout main && git merge flow/f1`:                                 true,
		"MAIN_ROOT=`git rev-parse --show-toplevel`; cd \"$MAIN_ROOT\" && git merge flow/f1":                    true,
		"export MAIN_ROOT=/src/x; cd ${MAIN_ROOT}/web && git merge flow/f1":                                    true,
		`cd "$(git -C "$(git rev-parse --git-common-dir)/.." rev-parse --show-toplevel)" && git merge flow/f1`: true,
		"cd `git rev-parse --show-toplevel` && git merge flow/f1":                                              true,
		// back on a directory the guard can follow
		mainRoot + `cd "$MAIN_ROOT" && cd /src/wt && git merge x`: false,
		mainRoot + `git -C /src/wt merge x`:                       false,
		// a computed directory inside a substitution does not leak out of it
		`X=$(cd "$(dirname "$0")" && pwd); git merge x`: false,
		// a variable the command does not assign keeps the unsure rule
		`cd "$OTHER" && git merge x`:   false,
		mainRoot + `git merge --abort`: false,
	} {
		if got := hasMergeMain(cmd, inWorktree); got != want {
			t.Errorf("in a worktree: DetectAll(%q) has merge-main = %v, want %v", cmd, got, want)
		}
	}
}

func TestDetect_TimeWithOptions(t *testing.T) {
	for _, cmd := range []string{"time -p git push", "time -p -- git push"} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != Push {
			t.Errorf("Detect(%q) = %q, want push", cmd, kind)
		}
	}
}

func TestSegments_EveryReleaseSegmentInOrder(t *testing.T) {
	cmd := "git add -A && git commit -m \"$(cat <<'EOF'\nfeat: x\n\ngit push in the body\nEOF\n)\" && " +
		"git push origin HEAD:main --force; gh pr merge 3 --squash\nmake release VERSION=1 && git push origin v1"
	got := Segments(cmd, on("feature"), []string{"make release"})
	want := []string{"git push origin HEAD:main --force", "gh pr merge 3 --squash", "make release VERSION=1", "git push origin v1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Segments = %q, want %q", got, want)
	}
	if got := Segments("git status && echo 'git push'", on("main"), nil); got != nil {
		t.Errorf("no release: Segments = %q, want nil", got)
	}
	if got := Segments("cd /src/main && git merge feature", at(map[string]string{"/src/main": "main"}), nil); !reflect.DeepEqual(got, []string{"git merge feature"}) {
		t.Errorf("merge in the main checkout: Segments = %q", got)
	}
}

func TestDirect_GitGhOrDeployItself(t *testing.T) {
	deploy := []string{"make release", "./deploy.sh"}
	for _, seg := range []string{
		"git push origin main", "git push --force-with-lease origin HEAD", "git -C ../x push",
		"gh pr merge 3 --squash", "gh -R o/r pr merge 3", "git merge --no-ff feature",
		"make release", "make release -j4", "./deploy.sh prod", `git push origin "main"`,
	} {
		if !Direct(seg, deploy) {
			t.Errorf("Direct(%q) = false, want true", seg)
		}
	}
	for _, seg := range []string{
		"env GIT_SSH_COMMAND=x git push", "GIT_SSH_COMMAND=x git push", "sudo git push", "nohup git push",
		"timeout 60 git push", "time git push", "time -p git push", "command git push", "exec git push",
		"/usr/bin/git push", "./git push", "env make release",
		"git -c core.sshCommand=x push", "git --config-env=core.sshCommand=E push", "git --config-env core.sshCommand=E push",
		"git --exec-path=/tmp/x push", "git push --receive-pack=x origin", "git push --receive-pack x origin",
		"git push --exec=x origin", "git push --upload-pack=x", "git push --rec=x origin", `git push "--receive-pack=x" origin`,
		"make release VERSION=1", "make release -f x.mk", "make release -fx.mk", "make release -sf x.mk",
		"make release --file=x.mk", "make release --makefile x.mk", "make release --makef x.mk", "make release -C /tmp",
		"make release --directory=/tmp", "make release --dir /tmp", "make release --eval 'x: ; touch y'",
		"make release -E 'x: ; touch y'", "make release SHELL=/tmp/sh", "make release X!=id", "./deploy.sh --env=prod",
		"echo hi", "",
	} {
		if Direct(seg, deploy) {
			t.Errorf("Direct(%q) = true, want false", seg)
		}
	}
}

func TestDetect_SubstitutionInsideDoubleQuotes(t *testing.T) {
	// Claude Code's commit form: a heredoc inside "$(…)". Its body may hold any quote or
	// parenthesis; none of them closes the string, so the push after it is seen.
	commit := "git commit -m \"$(cat <<'EOF'\nfix: 5\" screen (and a ` too)\n\nCo-Authored-By: x\nEOF\n)\""
	for cmd, want := range map[string]Kind{
		commit + " && git push":                               Push,
		commit + "\ngit push origin HEAD":                     Push,
		`git commit -m "it's (really) done" && git push`:      Push,
		`OUT="$(git push 2>&1)"`:                              Push,
		"echo \"`git push`\"":                                 Push,
		"x=`git push`":                                        Push,
		`echo "$(echo "a" && gh pr merge 3)"`:                 PRMerge,
		`git -C "$(dirname "$(pwd)")" merge feature`:          MergeMain,
		`echo "$(echo git push)"`:                             "",
		`echo "cost \$(5) and \"quoted\" text" && git status`: "",
		commit + " && git status":                             "",
	} {
		if kind, _ := Detect(cmd, on("feature"), nil); kind != want {
			t.Errorf("Detect(%q) = %q, want %q", cmd, kind, want)
		}
	}
}

func TestDetect_UnterminatedInputDoesNotPanic(t *testing.T) {
	for cmd, want := range map[string]Kind{
		"echo `":               "",
		`echo "`:               "",
		`echo '`:               "",
		"echo \"$(echo `)\"":   "",
		`echo "$(`:             "",
		"git push `":           Push,
		`git push "`:           Push,
		"x=`git push":          Push,
		`OUT="$(git push 2>&1`: Push,
		"gh pr merge 3 '":      PRMerge,
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("Detect(%q) panicked: %v", cmd, r)
				}
			}()
			if kind, _ := Detect(cmd, on("feature"), nil); kind != want {
				t.Errorf("Detect(%q) = %q, want %q", cmd, kind, want)
			}
			_ = CallsDecisionEndpoint(cmd)
		}()
	}
}

func FuzzDetect_NoPanic(f *testing.F) {
	for _, seed := range []string{
		"git commit -m \"$(cat <<'EOF'\nx\" (y)\nEOF\n)\" && git push",
		"echo `", `echo "$(`, "x=$((1<<3)) <<< \"a\"", `cd "$(dirname "$0")" && git merge x`, "a\\",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		Detect(cmd, on("main"), []string{"make release"})
		CallsDecisionEndpoint(cmd)
	})
}
