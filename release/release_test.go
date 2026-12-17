package release

import "testing"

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
		if kind, seg := Detect(cmd, "feature", nil); kind != Push || seg == "" {
			t.Errorf("Detect(%q) = %q, %q; want push and a segment", cmd, kind, seg)
		}
	}
}

func TestDetect_ReturnsMatchingSegment(t *testing.T) {
	kind, seg := Detect("make test && git push origin HEAD; echo done", "feature", nil)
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
		if kind, seg := Detect(cmd, "main", nil); kind != "" || seg != "" {
			t.Errorf("Detect(%q) = %q, %q; want none", cmd, kind, seg)
		}
	}
}

func TestDetect_MergeMain(t *testing.T) {
	if kind, _ := Detect("git merge feature", "main", nil); kind != MergeMain {
		t.Errorf("on main: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git merge --no-ff feature", "master", nil); kind != MergeMain {
		t.Errorf("on master: kind = %q, want merge-main", kind)
	}
	if kind, seg := Detect("git merge main", "feature", nil); kind != "" || seg != "" {
		t.Errorf("merging main into a feature branch: %q, %q; want none", kind, seg)
	}
	if kind, _ := Detect("git checkout main && git merge feature", "feature", nil); kind != MergeMain {
		t.Errorf("checkout main then merge: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git switch master; git merge feature", "feature", nil); kind != MergeMain {
		t.Errorf("switch master then merge: kind = %q, want merge-main", kind)
	}
	if kind, _ := Detect("git checkout main && git checkout feature && git merge x", "feature", nil); kind != "" {
		t.Errorf("back on feature: kind = %q, want none", kind)
	}
	if kind, _ := Detect("git merge feature", "", nil); kind != "" {
		t.Errorf("unknown branch: kind = %q, want none", kind)
	}
}

func TestDetect_PRMerge(t *testing.T) {
	for _, cmd := range []string{"gh pr merge 12", "gh pr merge --squash", "gh -R o/r pr merge 3", "make x && gh pr merge"} {
		if kind, _ := Detect(cmd, "feature", nil); kind != PRMerge {
			t.Errorf("Detect(%q) = %q, want pr-merge", cmd, kind)
		}
	}
}

func TestDetect_DeployPrefix(t *testing.T) {
	deploy := []string{"make release", "./deploy.sh"}
	for _, cmd := range []string{"make release VERSION=1.2.3", "make release", "FOO=1 ./deploy.sh prod", "make test && make release"} {
		if kind, _ := Detect(cmd, "feature", deploy); kind != Deploy {
			t.Errorf("Detect(%q) = %q, want deploy", cmd, kind)
		}
	}
	for _, cmd := range []string{"make releases", "make  test", "echo make release", "./deploy.sh.bak"} {
		if kind, _ := Detect(cmd, "feature", deploy); kind != "" {
			t.Errorf("Detect(%q) = %q, want none", cmd, kind)
		}
	}
	if kind, _ := Detect("make release", "feature", nil); kind != "" {
		t.Errorf("no deploy entries: kind = %q, want none", kind)
	}
}

func TestDetect_HeredocBodyIgnored(t *testing.T) {
	cmd := "cat > notes.md <<'EOF'\ngit push\ngh pr merge 3\nEOF\necho ok"
	if kind, seg := Detect(cmd, "main", nil); kind != "" {
		t.Fatalf("heredoc body: %q, %q; want none", kind, seg)
	}
	cmd = "cat <<EOF\nmake release\nEOF\ngit push"
	if kind, _ := Detect(cmd, "feature", []string{"make release"}); kind != Push {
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
