package project

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

// scaleFiles is the mount TestFileCache20KScale and BenchmarkFileCache20K
// fill: a 20,000-file project, as a large repository's is.
const scaleFiles = 20_000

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

// TestFileCache20KScale holds the file cache to a large project: the cached
// listing answers from memory without walking the disk again, and the
// incremental path keeps the count exact as files come and go.
func TestFileCache20KScale(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	svc, _ := scaleCache(t, root, scaleFiles)

	l, err := svc.Files(t.Context())
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(l.Files) != scaleFiles {
		t.Fatalf("cached listing = %d files, want %d", len(l.Files), scaleFiles)
	}
	walks := svc.cache.WalkCount()

	// The cached read: no walk, and a few milliseconds at most for 20,000
	// entries. The fastest of many reads is the one measured, so that a
	// machine that schedules the test out mid-read does not decide it; the
	// race detector's run is several times slower than a plain one.
	const reads = 20
	fastest := time.Duration(math.MaxInt64)
	for range reads {
		start := time.Now()
		if _, err := svc.Files(t.Context()); err != nil {
			t.Fatalf("cached Files: %v", err)
		}
		fastest = min(fastest, time.Since(start))
	}
	if got := svc.cache.WalkCount(); got != walks {
		t.Fatalf("a cached Files walked the disk: walks %d → %d", walks, got)
	}
	if fastest > 15*time.Millisecond {
		t.Fatalf("a cached Files of %d files took %s", scaleFiles, fastest)
	}

	// An incremental create lands in the cache with no walk.
	created := filepath.Join(root, "d000", "new.md")
	if err := os.MkdirAll(filepath.Dir(created), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{{Path: created, Op: "create"}}})
	if l, _ = svc.Files(t.Context()); len(l.Files) != scaleFiles+1 {
		t.Fatalf("after a create: %d files, want %d", len(l.Files), scaleFiles+1)
	}

	// An incremental delete of a directory drops its whole subtree, the new
	// file in it included.
	dir := filepath.Join(root, "d000")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	svc.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{{Path: dir, Op: "remove"}}})
	if l, _ = svc.Files(t.Context()); len(l.Files) != scaleFiles-100 {
		t.Fatalf("after a directory's removal: %d files, want %d", len(l.Files), scaleFiles-100)
	}
	if got := svc.cache.WalkCount(); got != walks {
		t.Fatalf("the incremental path walked the disk: walks %d → %d", walks, got)
	}
	t.Logf("cached Files of %d files: fastest %s of %d reads", scaleFiles, fastest, reads)
}

// BenchmarkFileCache20K measures the two paths that keep a large project
// responsive: the cached listing, and a batch of saves landing on it.
func BenchmarkFileCache20K(b *testing.B) {
	root := b.TempDir()
	svc, m := scaleCache(b, root, scaleFiles)
	c := svc.cache
	mounts := []Mount{m}

	// The batch's files are written for real, that each change stats one.
	dir := filepath.Join(root, "d000")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	var batch fsplugin.Batch
	for i := range 100 {
		p := filepath.Join(dir, fmt.Sprintf("f%05d.md", i))
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			b.Fatal(err)
		}
		batch.Changes = append(batch.Changes, fsplugin.Change{Path: p, Op: "write"})
	}

	b.Run("ListFiles", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := c.Listing(context.Background(), mounts); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ApplyBatch", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			c.ApplyBatch(batch)
		}
	})
}

func relList(l Listing) []string {
	out := make([]string, len(l.Files))
	for i, f := range l.Files {
		out[i] = f.Rel
	}
	slices.Sort(out)
	return out
}

// scaleCache seeds the mount at root with n files laid out as a project's
// tree is, without writing them: the scale under test is the cache's, and
// 20,000 files on disk would cost the suite more than they tell it.
func scaleCache(tb testing.TB, root string, n int) (*Service, Mount) {
	tb.Helper()
	svc := New([]string{root}, false, nil)
	if _, err := svc.Files(context.Background()); err != nil {
		tb.Fatalf("the empty mount does not list: %v", err)
	}
	mounts, err := svc.Mounts(context.Background())
	if err != nil || len(mounts) != 1 {
		tb.Fatalf("mounts = %v, %v", mounts, err)
	}
	m := mounts[0]
	svc.cache.mu.Lock()
	defer svc.cache.mu.Unlock()
	mc := svc.cache.mounts[m.ID]
	if mc == nil {
		tb.Fatalf("the mount %q is not cached", m.ID)
	}
	fillFiles(mc.files, m, root, n)
	return svc, m
}

// fillFiles puts n files into files, a hundred to a directory.
func fillFiles(files map[string]FileRef, m Mount, root string, n int) {
	for i := range n {
		rel := fmt.Sprintf("d%03d/f%05d.md", i/100, i)
		files[rel] = FileRef{Mount: m.ID, Rel: rel, Path: filepath.Join(root, rel)}
	}
}
