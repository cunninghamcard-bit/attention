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

func TestHandlePathMovedAndDeletedMigratesOpenTabs(t *testing.T) {
	ws := newWorkspace(t.Context(), nil, nil, nil, nil, nil, nil, nil, fsplugin.FS{}, projectplugin.Project{})
	ws.setMounts([]projectplugin.Mount{
		{ID: "a", Name: "alpha", Path: "/alpha"},
		{ID: "b", Name: "beta", Path: "/beta"},
	})

	ws.Open("/alpha/pkg/main.go", nil, false)
	origTab := ws.activeTab()
	origID := origTab.id

	// Single-file cross-project move preserves tab ID and migrates path/address/project.
	ws.handlePathMoved(projectplugin.PathMoved{
		OldPath: "/alpha/pkg/main.go",
		NewPath: "/beta/cmd/app.go",
		IsDir:   false,
	})
	if ws.ActivePath() != "/beta/cmd/app.go" || ws.activeTab().id != origID {
		t.Fatalf("after file move: path=%q id=%d (want /beta/cmd/app.go, id=%d)", ws.ActivePath(), ws.activeTab().id, origID)
	}
	if m, ok := ws.ActiveProject(); !ok || m.ID != "b" {
		t.Fatalf("ActiveProject after cross-project move = %+v, %v", m, ok)
	}

	// Directory move migrates nested open tabs.
	ws.handlePathMoved(projectplugin.PathMoved{
		OldPath: "/beta/cmd",
		NewPath: "/beta/internal",
		IsDir:   true,
	})
	if ws.ActivePath() != "/beta/internal/app.go" {
		t.Fatalf("after dir move: path=%q, want /beta/internal/app.go", ws.ActivePath())
	}

	// Delete closes matching open tabs.
	ws.handlePathDeleted(projectplugin.PathDeleted{Path: "/beta/internal", IsDir: true})
	if ws.ActivePath() != "" {
		t.Fatalf("after dir delete: active path = %q, want empty", ws.ActivePath())
	}
}
