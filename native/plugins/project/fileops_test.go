package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

func TestMovePathBlocksOverwriteAndEmitsEvent(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	src := filepath.Join(root, "a.go")
	dst := filepath.Join(root, "b.go")
	if err := os.WriteFile(src, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	var moved []PathMoved
	svc := New([]string{root}, false, nil)
	svc.emitMoved = func(ev PathMoved) { moved = append(moved, ev) }

	// Existing destination must not be silently overwritten.
	if err := svc.MovePath(t.Context(), src, dst); !errors.Is(err, ErrTargetExists) {
		t.Fatalf("MovePath to existing dst err = %v, want ErrTargetExists", err)
	}
	if len(moved) != 0 {
		t.Fatalf("unexpected moved event on failure: %+v", moved)
	}

	// Move to a free path succeeds and emits PathMoved.
	free := filepath.Join(root, "c.go")
	if err := svc.MovePath(t.Context(), src, free); err != nil {
		t.Fatalf("MovePath to free dst: %v", err)
	}
	if len(moved) != 1 || moved[0].OldPath != src || moved[0].NewPath != free || moved[0].IsDir {
		t.Fatalf("moved events = %+v", moved)
	}
}

func TestDeletePathDefaultsToTrashAndEmitsEvent(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	f1 := filepath.Join(root, "one.go")
	f2 := filepath.Join(root, "two.go")
	for _, f := range []string{f1, f2} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var trashed, removed []string
	var deleted []PathDeleted
	svc := New([]string{root}, false, nil)
	svc.fs = fsplugin.FS{
		Trash: func(_ context.Context, p string) error {
			trashed = append(trashed, p)
			return os.Remove(p)
		},
		Remove: func(_ context.Context, p string) error {
			removed = append(removed, p)
			return os.Remove(p)
		},
	}
	svc.emitDeleted = func(ev PathDeleted) { deleted = append(deleted, ev) }

	if err := svc.DeletePath(t.Context(), f1, false); err != nil {
		t.Fatalf("DeletePath(trash): %v", err)
	}
	if len(trashed) != 1 || trashed[0] != f1 || len(removed) != 0 {
		t.Fatalf("trashed=%v removed=%v", trashed, removed)
	}

	if err := svc.DeletePath(t.Context(), f2, true); err != nil {
		t.Fatalf("DeletePath(permanent): %v", err)
	}
	if len(removed) != 1 || removed[0] != f2 {
		t.Fatalf("removed=%v", removed)
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted events = %+v", deleted)
	}
}

func TestDuplicatePathAvoidsCollisions(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	src := filepath.Join(root, "main.go")
	if err := os.WriteFile(src, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New([]string{root}, false, nil)

	c1, err := svc.DuplicatePath(t.Context(), src)
	if err != nil || filepath.Base(c1) != "main copy.go" {
		t.Fatalf("first duplicate = %q, %v", c1, err)
	}
	c2, err := svc.DuplicatePath(t.Context(), src)
	if err != nil || filepath.Base(c2) != "main copy 2.go" {
		t.Fatalf("second duplicate = %q, %v", c2, err)
	}
}
