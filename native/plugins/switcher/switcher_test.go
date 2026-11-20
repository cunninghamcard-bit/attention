package switcher

import (
	"strings"
	"testing"

	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

func TestCurrentProjectBucketPrecedesOtherProjects(t *testing.T) {
	ws := &stubWS{
		active: projectplugin.Mount{ID: "octogo", Name: "octogo", Path: "/octogo"},
		hasAct: true,
	}
	s := New(t.Context(), ws, nil, nil, nil)
	s.SetListing(projectplugin.Listing{Files: []projectplugin.FileRef{
		{Mount: "attention", Rel: "main.go", Path: "/attention/main.go"},
		{Mount: "octogo", Rel: "cmd/main.go", Path: "/octogo/cmd/main.go"},
		{Mount: "rutis", Rel: "main.go", Path: "/rutis/main.go"},
	}})

	got := s.items("main.go")
	if len(got) != 3 {
		t.Fatalf("items = %+v", got)
	}
	if got[0].Hint != "octogo" {
		t.Fatalf("first item should come from active project octogo, got %+v", got[0])
	}
}

func TestAtProjectScopeFiltersToProject(t *testing.T) {
	ws := &stubWS{
		active: projectplugin.Mount{ID: "attention", Name: "attention", Path: "/attention"},
		hasAct: true,
	}
	s := New(t.Context(), ws, nil, nil, nil)
	s.SetListing(projectplugin.Listing{Files: []projectplugin.FileRef{
		{Mount: "attention", Rel: "main.go", Path: "/attention/main.go"},
		{Mount: "octogo", Rel: "pr.go", Path: "/octogo/pr.go"},
		{Mount: "octogo", Rel: "main.go", Path: "/octogo/main.go"},
	}})

	onlyOcto := s.items("@oct main")
	if len(onlyOcto) != 1 || onlyOcto[0].Hint != "octogo" || onlyOcto[0].Label != "main.go" {
		t.Fatalf("@oct main = %+v", onlyOcto)
	}

	allOcto := s.items("@octogo")
	if len(allOcto) != 2 {
		t.Fatalf("@octogo = %+v", allOcto)
	}
	for _, it := range allOcto {
		if it.Hint != "octogo" {
			t.Fatalf("unexpected mount in @octogo: %+v", it)
		}
	}
}

type stubWS struct {
	active projectplugin.Mount
	hasAct bool
}

func (w *stubWS) Open(string, *tabtypes.Nav, bool) {}

func (w *stubWS) Display(path string) string { return strings.TrimPrefix(path, "/") }

func (w *stubWS) RecentFiles() []string { return nil }

func (w *stubWS) ActiveProject() (projectplugin.Mount, bool) { return w.active, w.hasAct }
