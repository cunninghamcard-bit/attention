package workspace

import (
	"testing"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
)

func TestLayoutHistoryUndoAndRedoSplit(t *testing.T) {
	ws := newWorkspace(t.Context(), nil, nil, nil, nil, nil, nil, nil, fsplugin.FS{}, projectplugin.Project{})
	ws.setMounts([]projectplugin.Mount{{ID: "m", Name: "m", Path: "/m"}})

	ws.Open("/m/a.go", nil, false)
	if len(ws.groups()) != 1 {
		t.Fatalf("initial groups = %d, want 1", len(ws.groups()))
	}

	ws.OpenSplitPath("/m/b.go")
	if len(ws.groups()) != 2 {
		t.Fatalf("after OpenSplitPath groups = %d, want 2", len(ws.groups()))
	}
	if !ws.CanUndoLayout() {
		t.Fatal("expected CanUndoLayout after split")
	}

	if !ws.UndoLayout() {
		t.Fatal("UndoLayout returned false")
	}
	if len(ws.groups()) != 1 || ws.ActivePath() != "/m/a.go" {
		t.Fatalf("after UndoLayout: groups=%d active=%q", len(ws.groups()), ws.ActivePath())
	}
	if !ws.CanRedoLayout() {
		t.Fatal("expected CanRedoLayout after undo")
	}

	if !ws.RedoLayout() {
		t.Fatal("RedoLayout returned false")
	}
	if len(ws.groups()) != 2 {
		t.Fatalf("after RedoLayout: groups=%d, want 2", len(ws.groups()))
	}
}
