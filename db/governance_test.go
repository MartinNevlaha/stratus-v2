package db

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func writeProjectFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return path
}

func indexedPaths(t *testing.T, d *DB, root string) []string {
	t.Helper()
	rows, err := d.sql.Query(`SELECT DISTINCT file_path FROM docs WHERE project = ?`, root)
	if err != nil {
		t.Fatalf("query docs: %v", err)
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatalf("scan: %v", err)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatalf("rel %s: %v", p, err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	sort.Strings(paths)
	return paths
}

func TestIndexGovernance_SkipsWhatClaudeCodeLoadsItself(t *testing.T) {
	d := openTestDB(t)
	root := t.TempDir()
	for _, rel := range []string{
		".claude/rules/a.md",
		".claude/skills/x/SKILL.md",
		".claude/agents/a.md",
		"CLAUDE.md",
		"sub/CLAUDE.md",
		"docs/decisions/adr-1.md",
		"docs/architecture.md",
		"docs/architecture/x.md",
		"README.md",
	} {
		writeProjectFile(t, root, rel, "# Title\n\nbody of "+rel+"\n")
	}

	if err := d.IndexGovernance(root); err != nil {
		t.Fatalf("IndexGovernance: %v", err)
	}

	want := []string{"README.md", "docs/architecture.md", "docs/architecture/x.md", "docs/decisions/adr-1.md"}
	got := indexedPaths(t, d, root)
	if len(got) != len(want) {
		t.Fatalf("indexed paths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("indexed paths = %v, want %v", got, want)
		}
	}

	docs, err := d.SearchDocs("", "architecture", root, 10)
	if err != nil {
		t.Fatalf("SearchDocs: %v", err)
	}
	if len(docs) != 2 {
		t.Errorf("architecture docs = %d, want 2 (docs/architecture.md and docs/architecture/x.md)", len(docs))
	}
}

func TestIndexGovernance_DropsRowsOfRemovedGlobs(t *testing.T) {
	d := openTestDB(t)
	root := t.TempDir()
	rule := writeProjectFile(t, root, ".claude/rules/a.md", "# Rule\n\nzebrafish policy\n")
	writeProjectFile(t, root, "docs/decisions/adr-1.md", "# ADR\n\nkept narwhal decision\n")
	otherRoot := t.TempDir()
	otherRule := filepath.Join(otherRoot, ".claude", "rules", "b.md")

	// Rows left by an earlier version that still indexed rules: one for this
	// project and one for another project sharing the database.
	for _, row := range []struct{ path, project string }{{rule, root}, {otherRule, otherRoot}} {
		if _, err := d.sql.Exec(`INSERT INTO docs (file_path, chunk_index, title, content, doc_type, file_hash, project)
			VALUES (?, 0, 'Rule', 'zebrafish policy', 'rule', 'h', ?)`, row.path, row.project); err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}
	if docs, _ := d.SearchDocs("zebrafish", "", "", 10); len(docs) != 2 {
		t.Fatalf("seeded rows found = %d, want 2", len(docs))
	}

	if err := d.IndexGovernance(root); err != nil {
		t.Fatalf("IndexGovernance: %v", err)
	}

	docs, err := d.SearchDocs("zebrafish", "", "", 10)
	if err != nil {
		t.Fatalf("SearchDocs: %v", err)
	}
	if len(docs) != 1 || docs[0].Project != otherRoot {
		t.Errorf("after indexing, zebrafish rows = %+v, want only the other project's row", docs)
	}
	if docs, _ := d.SearchDocs("narwhal", "", root, 10); len(docs) != 1 {
		t.Errorf("ADR rows found = %d, want 1", len(docs))
	}
}

func TestIndexGovernance_KeepsUnchangedDocsOlderThanADay(t *testing.T) {
	d := openTestDB(t)
	root := t.TempDir()
	writeProjectFile(t, root, "docs/architecture.md", "# Arch\n\nkept pangolin design\n")

	if err := d.IndexGovernance(root); err != nil {
		t.Fatalf("IndexGovernance: %v", err)
	}
	if _, err := d.sql.Exec(`UPDATE docs SET indexed_at = datetime('now', '-3 days') WHERE project = ?`, root); err != nil {
		t.Fatalf("age rows: %v", err)
	}
	if err := d.IndexGovernance(root); err != nil {
		t.Fatalf("second IndexGovernance: %v", err)
	}

	if docs, err := d.SearchDocs("pangolin", "", root, 10); err != nil || len(docs) != 1 {
		t.Errorf("rows after the second run = %d (%v), want 1: an unchanged file stays indexed", len(docs), err)
	}
}
