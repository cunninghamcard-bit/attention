package project

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestGitignorePatternsAndNegation(t *testing.T) {
	gi := parseGitignore(`
# comments and blanks
*.log
!important.log
dist/
/rootonly.txt
docs/**/*.tmp
`)
	cases := []struct {
		rel   string
		isDir bool
		want  bool
	}{
		{"app.log", false, true},
		{"sub/app.log", false, true},
		{"important.log", false, false},
		{"dist", true, true},
		{"dist", false, false},
		{"rootonly.txt", false, true},
		{"sub/rootonly.txt", false, false},
		{"docs/a/b/c.tmp", false, true},
		{"docs/x.tmp", false, true},
		{"src/main.go", false, false},
	}
	for _, tc := range cases {
		if got := gi.ignored(tc.rel, tc.isDir); got != tc.want {
			t.Errorf("ignored(%q, dir=%v) = %v, want %v", tc.rel, tc.isDir, got, tc.want)
		}
	}
}

func TestFilesRespectsGitignoreAndBuildDirs(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "*.log\n!keep.log\ngenerated/\n")
	write("main.go", "package main\n")
	write("keep.log", "keep")
	write("debug.log", "drop")
	write("generated/out.go", "drop")
	write("target/debug/bin", "drop")
	write("dist/bundle.js", "drop")
	write(".venv/lib/x.py", "drop")
	write("__pycache__/a.pyc", "drop")

	svc := New([]string{root}, false, nil)
	listing, err := svc.Files(t.Context())
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	var rels []string
	for _, f := range listing.Files {
		rels = append(rels, f.Rel)
	}
	slices.Sort(rels)
	want := []string{".gitignore", "keep.log", "main.go"}
	if !slices.Equal(rels, want) {
		t.Fatalf("Files = %v, want %v", rels, want)
	}
}
