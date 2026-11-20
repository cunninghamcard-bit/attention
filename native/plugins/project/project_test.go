package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arcships/rutis/go/rutis/rutistest"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

func TestConfigMountsAddAndRemove(t *testing.T) {
	root := t.TempDir()
	extra := t.TempDir()
	loaded := loadProject(t, root)

	var mounts []Mount
	call(t, loaded, "mounts", &mounts)
	if len(mounts) != 1 || mounts[0].Path != root {
		t.Fatalf("config mounts = %+v, want %s", mounts, root)
	}

	var added Mount
	call(t, loaded, "addMount", &added, extra)
	if added.Path != extra {
		t.Fatalf("addMount = %+v", added)
	}
	call(t, loaded, "mounts", &mounts)
	if len(mounts) != 2 {
		t.Fatalf("after add: %+v", mounts)
	}

	call(t, loaded, "removeMount", nil, added.ID)
	call(t, loaded, "mounts", &mounts)
	if len(mounts) != 1 || mounts[0].Path != root {
		t.Fatalf("after remove: %+v", mounts)
	}
}

func TestFilesSkipsNodeModulesAndGit(t *testing.T) {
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
	write("keep.md", "keep")
	write("nested/ok.md", "ok")
	write("node_modules/pkg/index.js", "skip")
	write(".git/config", "skip")

	loaded := loadProject(t, root)
	var listing Listing
	call(t, loaded, "files", &listing)

	var rels []string
	for _, f := range listing.Files {
		rels = append(rels, f.Rel)
	}
	if listing.Truncated {
		t.Fatalf("truncated: %+v", listing)
	}
	if len(rels) != 2 {
		t.Fatalf("files = %v", rels)
	}
	seen := map[string]bool{}
	for _, r := range rels {
		seen[r] = true
	}
	if !seen["keep.md"] || !seen["nested/ok.md"] {
		t.Fatalf("files = %v", rels)
	}
}

// The service runs the SearchEngine.ts port (its own tests are in
// searchengine_test.go): this covers the call through rutis.
func TestSearchCaseLimitFiltersAndMultipleMatches(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("dup.md", "abc abc\n")
	write("case.md", "Foo foo FOO\n")
	write("x1.md", "x\n")
	write("x2.md", "x\n")
	write("x3.md", "x\n")

	loaded := loadProject(t, root)
	search := func(q Query) SearchResult {
		t.Helper()
		var res SearchResult
		call(t, loaded, "search", &res, q)
		return res
	}
	matches := func(res SearchResult) int {
		n := 0
		for _, f := range res.Files {
			n += len(f.Matches)
		}
		return n
	}

	if res := search(Query{Text: "foo"}); len(res.Files) != 1 || matches(res) != 3 {
		t.Fatalf("case-insensitive foo = %+v", res)
	}
	if res := search(Query{Text: "Foo", CaseSensitive: true}); matches(res) != 1 || res.Files[0].Matches[0].Col != 1 {
		t.Fatalf("case-sensitive Foo = %+v", res)
	}
	if res := search(Query{Text: "x", Limit: 2}); len(res.Files) != 2 || !res.Truncated {
		t.Fatalf("limit 2 = %+v", res)
	}
	if res := search(Query{Text: "file:case"}); len(res.Files) != 1 || res.Files[0].Rel != "case.md" || res.Files[0].ModTime == 0 {
		t.Fatalf("file:case = %+v", res)
	}

	multi := search(Query{Text: "abc"})
	if len(multi.Files) != 1 || matches(multi) != 2 {
		t.Fatalf("two matches on one line = %+v", multi)
	}
	ms := multi.Files[0].Matches
	if ms[0].Line != 1 || ms[1].Line != 1 || ms[0].Col == ms[1].Col {
		t.Fatalf("want both on line 1 at distinct columns: %+v", ms)
	}
	for _, m := range ms {
		if !strings.Contains(m.Text, "abc abc") {
			t.Fatalf("line text = %q", m.Text)
		}
	}
}

func TestRenamePinReorderAndPersistence(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	a := filepath.Join(t.TempDir(), "alpha")
	b := filepath.Join(t.TempDir(), "beta")
	c := filepath.Join(t.TempDir(), "gamma")
	for _, d := range []string{a, b, c} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	svc := New([]string{a, b, c}, true, nil)
	ms, _ := svc.Mounts(t.Context())
	if len(ms) != 3 || ms[0].Order != 0 || ms[1].Order != 1 || ms[2].Order != 2 {
		t.Fatalf("initial mounts = %+v", ms)
	}

	if err := svc.RenameMount(t.Context(), ms[0].ID, "   "); err == nil {
		t.Fatalf("expected error on empty rename")
	}
	if err := svc.RenameMount(t.Context(), ms[0].ID, ms[1].Name); err == nil {
		t.Fatalf("expected error on duplicate rename")
	}
	if err := svc.RenameMount(t.Context(), ms[0].ID, "Core Alpha"); err != nil {
		t.Fatalf("RenameMount: %v", err)
	}
	if err := svc.SetMountPinned(t.Context(), ms[1].ID, true); err != nil {
		t.Fatalf("SetMountPinned: %v", err)
	}
	if err := svc.ReorderMounts(t.Context(), []string{ms[2].ID, ms[0].ID}); err != nil {
		t.Fatalf("ReorderMounts: %v", err)
	}
	if err := svc.ReorderMounts(t.Context(), []string{"nonexistent"}); err == nil {
		t.Fatalf("expected error on unknown ID in ReorderMounts")
	}

	// Reload from persisted mounts.json and verify order, custom name, and pin survive.
	reloaded := New(nil, true, nil)
	got, _ := reloaded.Mounts(t.Context())
	if len(got) != 3 {
		t.Fatalf("reloaded mounts = %+v", got)
	}
	if got[0].Path != c || got[0].Order != 0 {
		t.Fatalf("got[0] = %+v, want %s at order 0", got[0], c)
	}
	if got[1].Path != a || got[1].Name != "Core Alpha" || got[1].Order != 1 {
		t.Fatalf("got[1] = %+v, want Core Alpha at order 1", got[1])
	}
	if got[2].Path != b || !got[2].Pinned || got[2].Order != 2 {
		t.Fatalf("got[2] = %+v, want pinned %s at order 2", got[2], b)
	}
}

func TestSameNameDisambiguation(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	base := t.TempDir()
	d1 := filepath.Join(base, "attention", "docs")
	d2 := filepath.Join(base, "octogo", "docs")
	for _, d := range []string{d1, d2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	svc := New([]string{d1}, false, nil)
	m2, err := svc.AddMount(t.Context(), d2)
	if err != nil {
		t.Fatalf("AddMount d2: %v", err)
	}
	ms, _ := svc.Mounts(t.Context())
	if len(ms) != 2 {
		t.Fatalf("mounts = %+v", ms)
	}
	if ms[0].Name != "docs (attention)" || m2.Name != "docs (octogo)" {
		t.Fatalf("disambiguated names = %q, %q; want docs (attention), docs (octogo)", ms[0].Name, m2.Name)
	}
	if ms[0].ID == ms[1].ID {
		t.Fatalf("duplicate IDs: %+v", ms)
	}
}

func TestNestingAndSymlinkNormalization(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	workspace := t.TempDir()
	parent := filepath.Join(workspace, "mono")
	childA := filepath.Join(parent, "svc-a")
	childB := filepath.Join(parent, "svc-b")
	grandchild := filepath.Join(childA, "internal")
	for _, d := range []string{childA, childB, grandchild} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkA := filepath.Join(workspace, "link-a")
	if err := os.Symlink(childA, linkA); err != nil {
		t.Fatal(err)
	}

	svc := New([]string{childA, childB}, false, nil)
	ms, _ := svc.Mounts(t.Context())
	if err := svc.SetMountPinned(t.Context(), ms[0].ID, true); err != nil {
		t.Fatal(err)
	}

	// Symlink to existing mount is recognized as same.
	chkSame, err := svc.CheckNesting(t.Context(), linkA)
	if err != nil || chkSame.Kind != NestingSame {
		t.Fatalf("CheckNesting(linkA) = %+v, %v", chkSame, err)
	}
	if m, err := svc.AddMount(t.Context(), linkA); err != nil || m.ID != ms[0].ID {
		t.Fatalf("AddMount(linkA) = %+v, %v", m, err)
	}

	// Child directory (direct or via symlink) is rejected with ErrNestedChild.
	if _, err := svc.AddMount(t.Context(), grandchild); !errors.Is(err, ErrNestedChild) {
		t.Fatalf("AddMount(grandchild) err = %v, want ErrNestedChild", err)
	}
	if _, err := svc.AddMount(t.Context(), filepath.Join(linkA, "internal")); !errors.Is(err, ErrNestedChild) {
		t.Fatalf("AddMount(linkA/internal) err = %v, want ErrNestedChild", err)
	}

	// Parent directory is rejected by AddMount, reported by CheckNesting, and absorbed by MergeMount.
	if _, err := svc.AddMount(t.Context(), parent); !errors.Is(err, ErrNestedParent) {
		t.Fatalf("AddMount(parent) err = %v, want ErrNestedParent", err)
	}
	chkParent, err := svc.CheckNesting(t.Context(), parent)
	if err != nil || chkParent.Kind != NestingParent || len(chkParent.Contained) != 2 {
		t.Fatalf("CheckNesting(parent) = %+v, %v", chkParent, err)
	}
	merged, err := svc.MergeMount(t.Context(), parent)
	if err != nil {
		t.Fatalf("MergeMount(parent): %v", err)
	}
	if len(merged.Merged) != 2 || !merged.Mount.Pinned {
		t.Fatalf("MergeMount result = %+v, want 2 merged and Pinned=true", merged)
	}
	after, _ := svc.Mounts(t.Context())
	if len(after) != 1 || after[0].Path != parent {
		t.Fatalf("mounts after merge = %+v", after)
	}
}

func TestResolve(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	root := filepath.Join(t.TempDir(), "repo")
	outside := filepath.Join(t.TempDir(), "other.go")
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "pkg", "main.go")
	if err := os.WriteFile(file, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := New([]string{root}, false, nil)

	res, err := svc.Resolve(t.Context(), file)
	if err != nil || !res.Found || res.Rel != "pkg/main.go" || res.Mount.Path != root {
		t.Fatalf("Resolve(file) = %+v, %v", res, err)
	}
	// Non-existent file inside mounted project still resolves cleanly.
	resNew, err := svc.Resolve(t.Context(), filepath.Join(root, "pkg", "future.go"))
	if err != nil || !resNew.Found || resNew.Rel != "pkg/future.go" {
		t.Fatalf("Resolve(future) = %+v, %v", resNew, err)
	}
	resRoot, err := svc.Resolve(t.Context(), root)
	if err != nil || !resRoot.Found || resRoot.Rel != "" {
		t.Fatalf("Resolve(root) = %+v, %v", resRoot, err)
	}
	resOut, err := svc.Resolve(t.Context(), outside)
	if err != nil || resOut.Found {
		t.Fatalf("Resolve(outside) = %+v, %v", resOut, err)
	}
}

func loadProject(t *testing.T, mounts ...string) *rutistest.Loaded {
	t.Helper()
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	fs, err := fsplugin.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fs.Close() })
	return rutistest.Load(t, Plugin, Config{Mounts: mounts}, map[string]any{
		"actions": actions.New(),
		"fs":      fs,
	})
}

func call(t *testing.T, loaded *rutistest.Loaded, method string, result any, args ...any) {
	t.Helper()
	if err := loaded.Service("project").Call(t.Context(), method, result, args...); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}
