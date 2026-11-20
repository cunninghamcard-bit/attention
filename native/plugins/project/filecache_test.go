package project

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

func TestFileCacheServesFromMemoryAndUpdatesIncrementally(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	write := func(rel, body string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(".gitignore", "*.log\n")
	write("a.go", "package main\n")

	svc := New([]string{root}, false, nil)
	l1, err := svc.Files(t.Context())
	if err != nil {
		t.Fatalf("first Files: %v", err)
	}
	if svc.cache.WalkCount() != 1 {
		t.Fatalf("walks after first Files = %d, want 1", svc.cache.WalkCount())
	}
	if got := relList(l1); !slices.Equal(got, []string{".gitignore", "a.go"}) {
		t.Fatalf("first Files = %v", got)
	}

	// Second Files call serves strictly from memory with zero extra walks.
	if _, err := svc.Files(t.Context()); err != nil {
		t.Fatalf("second Files: %v", err)
	}
	if svc.cache.WalkCount() != 1 {
		t.Fatalf("walks after cached Files = %d, want 1", svc.cache.WalkCount())
	}

	// Incremental create updates memory cache without re-walking; ignored files stay out.
	bPath := write("pkg/b.go", "package pkg\n")
	logPath := write("debug.log", "ignored")
	svc.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{
		{Path: bPath, Op: "create"},
		{Path: logPath, Op: "create"},
	}})
	l2, _ := svc.Files(t.Context())
	if svc.cache.WalkCount() != 1 {
		t.Fatalf("walks after incremental create = %d, want 1", svc.cache.WalkCount())
	}
	if got := relList(l2); !slices.Equal(got, []string{".gitignore", "a.go", "pkg/b.go"}) {
		t.Fatalf("after create = %v", got)
	}

	// Incremental remove drops the directory subtree with zero walks.
	if err := os.RemoveAll(filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	svc.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{
		{Path: filepath.Join(root, "pkg"), Op: "remove"},
	}})
	l3, _ := svc.Files(t.Context())
	if svc.cache.WalkCount() != 1 {
		t.Fatalf("walks after incremental remove = %d, want 1", svc.cache.WalkCount())
	}
	if got := relList(l3); !slices.Equal(got, []string{".gitignore", "a.go"}) {
		t.Fatalf("after remove = %v", got)
	}

	// Updating .gitignore invalidates only this mount and re-walks once.
	giPath := write(".gitignore", "*.log\na.go\n")
	svc.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{
		{Path: giPath, Op: "write"},
	}})
	l4, _ := svc.Files(t.Context())
	if svc.cache.WalkCount() != 2 {
		t.Fatalf("walks after .gitignore update = %d, want 2", svc.cache.WalkCount())
	}
	if got := relList(l4); !slices.Equal(got, []string{".gitignore"}) {
		t.Fatalf("after .gitignore update = %v", got)
	}
}

func relList(l Listing) []string {
	out := make([]string, len(l.Files))
	for i, f := range l.Files {
		out[i] = f.Rel
	}
	slices.Sort(out)
	return out
}
