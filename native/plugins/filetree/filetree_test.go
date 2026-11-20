package filetree

import (
	"context"
	"testing"
	"time"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/notice"
	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
)

func TestStateAfterToggle(t *testing.T) {
	tr, p := testTree(t, listingsAB())
	tr.setMounts(mountA())
	p.next(t)
	tr.toggleDir("/a/z")
	p.next(t)
	tr.toggleDir("/a/b")
	p.next(t)
	if got := string(tr.state()); got != `{"expanded":["/a","/a/b","/a/z"]}` {
		t.Fatalf("state = %s", got)
	}
}

func TestRestoreThenSetMountsExpands(t *testing.T) {
	tr, p := testTree(t, listingsAB())
	tr.restore([]byte(`{"expanded":["/a","/a/b","/a/gone"]}`))
	if got := string(tr.state()); got != `{"expanded":["/a","/a/b","/a/gone"]}` {
		t.Fatalf("state before mounts = %s", got)
	}
	tr.setMounts(mountA())
	p.next(t) // /a listed; /a/b becomes known and loadDir runs
	p.next(t) // /a/b listed
	if d := tr.dirs["/a"]; d == nil || !d.expanded || !d.loaded {
		t.Fatalf("mount: %+v", d)
	}
	if d := tr.dirs["/a/b"]; d == nil || !d.expanded || !d.loaded {
		t.Fatalf("restored nested: %+v", d)
	}
	if _, ok := tr.dirs["/a/gone"]; ok {
		t.Fatal("a path that never appeared is not created")
	}
	if got := string(tr.state()); got != `{"expanded":["/a","/a/b"]}` {
		t.Fatalf("a restored path its parent's listing lacks is forgotten: %s", got)
	}
	if d := tr.dirs["/a/z"]; d != nil && d.expanded {
		t.Fatal("a directory that was not restored stays collapsed")
	}
}

func TestBrowsingProjectDecoupledFromActive(t *testing.T) {
	listings := listingsAB()
	listings["/p2"] = []fsplugin.Entry{{Name: "x.go", Path: "/p2/x.go"}}
	tr, p := testTree(t, listings)
	tr.setMounts([]projectplugin.Mount{
		{ID: "a", Name: "alpha", Path: "/a"},
		{ID: "p2", Name: "beta", Path: "/p2"},
	})
	p.next(t) // /a
	p.next(t) // /p2

	tr.follow("/a/f.md")
	if tr.activeMount != "/a" || tr.browsing != "/a" || tr.isBrowsingOther() {
		t.Fatalf("after follow /a/f.md: activeMount=%q browsing=%q other=%v", tr.activeMount, tr.browsing, tr.isBrowsingOther())
	}

	// Manually switch browsing to /p2 without changing active file.
	tr.browseProject("/p2")
	if !tr.isBrowsingOther() || tr.browsing != "/p2" || tr.active != "/a/f.md" {
		t.Fatalf("after browseProject /p2: active=%q browsing=%q other=%v", tr.active, tr.browsing, tr.isBrowsingOther())
	}
	// Next frame follow on the same active file must keep browsing pinned to /p2.
	tr.follow("/a/f.md")
	if tr.browsing != "/p2" || !tr.isBrowsingOther() {
		t.Fatalf("follow overwrote pinned browsing: browsing=%q", tr.browsing)
	}
	rows := tr.treeRows()
	if len(rows) != 1 || rows[0].entry.Path != "/p2/x.go" {
		t.Fatalf("rows while browsing /p2 = %+v", rows)
	}

	// Back to active restores /a.
	tr.backToActive()
	if tr.browsing != "/a" || tr.isBrowsingOther() {
		t.Fatalf("after backToActive: browsing=%q other=%v", tr.browsing, tr.isBrowsingOther())
	}

	// Switching active file to /p2/x.go unpins and follows /p2.
	tr.browseProject("/a")
	tr.follow("/p2/x.go")
	if tr.activeMount != "/p2" || tr.browsing != "/p2" || tr.isBrowsingOther() {
		t.Fatalf("after follow /p2/x.go: activeMount=%q browsing=%q other=%v", tr.activeMount, tr.browsing, tr.isBrowsingOther())
	}
}

func TestOtherSingleDirAndAddAsProjectPromotion(t *testing.T) {
	listings := listingsAB()
	listings["/tmp/scratch"] = []fsplugin.Entry{
		{Name: "sub", Path: "/tmp/scratch/sub", Dir: true},
		{Name: "note.go", Path: "/tmp/scratch/note.go"},
	}
	listings["/tmp/scratch/sub"] = []fsplugin.Entry{
		{Name: "deep.go", Path: "/tmp/scratch/sub/deep.go"},
	}
	tr, p := testTree(t, listings)
	added := ""
	tr.project.AddMount = func(_ context.Context, path string) (projectplugin.Mount, error) {
		added = path
		return projectplugin.Mount{ID: "scratch", Name: "scratch", Path: path}, nil
	}
	tr.setMounts(mountA())
	p.next(t) // /a

	tr.follow("/tmp/scratch/note.go")
	p.next(t) // /tmp/scratch listed
	if tr.activeMount != "" || tr.otherDir != "/tmp/scratch" {
		t.Fatalf("Other mode: activeMount=%q otherDir=%q", tr.activeMount, tr.otherDir)
	}
	rows := tr.treeRows()
	if len(rows) != 2 || rows[0].entry.Path != "/tmp/scratch/sub" || rows[1].entry.Path != "/tmp/scratch/note.go" {
		t.Fatalf("Other rows = %+v", rows)
	}
	// Can expand downward inside Other without going above /tmp/scratch.
	tr.toggleDir("/tmp/scratch/sub")
	p.next(t) // /tmp/scratch/sub listed
	if got := tr.treeRows(); len(got) != 3 || got[1].entry.Path != "/tmp/scratch/sub/deep.go" {
		t.Fatalf("expanded Other rows = %+v", got)
	}

	// Promote /tmp/scratch via Add as project; mounts-changed updates setMounts.
	tr.addAsProject(tr.otherDir)
	deadline := time.Now().Add(2 * time.Second)
	for added == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if added != "/tmp/scratch" {
		t.Fatalf("AddMount called with %q, want /tmp/scratch", added)
	}
	tr.setMounts(append(mountA(), projectplugin.Mount{ID: "scratch", Name: "scratch", Path: "/tmp/scratch"}))
	if tr.otherDir != "" || tr.activeMount != "/tmp/scratch" || tr.browsing != "/tmp/scratch" {
		t.Fatalf("after promotion: otherDir=%q activeMount=%q browsing=%q", tr.otherDir, tr.activeMount, tr.browsing)
	}
}

func TestRemovingActiveMountFallsBackToOther(t *testing.T) {
	tr, p := testTree(t, listingsAB())
	tr.setMounts(mountA())
	p.next(t) // /a
	tr.follow("/a/f.md")
	if tr.activeMount != "/a" {
		t.Fatalf("activeMount = %q", tr.activeMount)
	}
	tr.setMounts(nil)
	p.next(t) // /a re-listed as Other dir
	if tr.activeMount != "" || tr.otherDir != "/a" {
		t.Fatalf("after removing mount: activeMount=%q otherDir=%q", tr.activeMount, tr.otherDir)
	}
}

func TestDuplicateAndTrashEntriesEmitNotices(t *testing.T) {
	tr, p := testTree(t, listingsAB())
	tr.notify = notice.New(func(fn func()) { fn() })
	var dupSrc, delPath string
	var delPerm bool
	tr.project.DuplicatePath = func(_ context.Context, src string) (string, error) {
		dupSrc = src
		return "/a/f copy.md", nil
	}
	tr.project.DeletePath = func(_ context.Context, path string, permanent bool) error {
		delPath, delPerm = path, permanent
		return nil
	}
	tr.setMounts(mountA())
	p.next(t) // /a

	tr.duplicateEntry("/a/f.md")
	p.next(t) // reloadDir trigger
	p.next(t) // loadDir result
	if dupSrc != "/a/f.md" {
		t.Fatalf("DuplicatePath called with %q", dupSrc)
	}

	tr.trashEntry("/a/f.md")
	p.next(t) // reloadDir trigger
	p.next(t) // loadDir result
	if delPath != "/a/f.md" || delPerm {
		t.Fatalf("DeletePath called with path=%q permanent=%v", delPath, delPerm)
	}
	if tr.notify.Count() != 2 {
		t.Fatalf("notice count = %d, want 2", tr.notify.Count())
	}
}

type posts chan func()

func testTree(t *testing.T, listings map[string][]fsplugin.Entry) (*Tree, posts) {
	t.Helper()
	p := make(posts, 64)
	fs := fsplugin.FS{
		List: func(_ context.Context, dir string) ([]fsplugin.Entry, error) {
			return listings[dir], nil
		},
		Watch:   func(context.Context, string) error { return nil },
		Unwatch: func(context.Context, string) error { return nil },
	}
	return newTree(t.Context(), fs, p.post), p
}

func (p posts) post(fn func()) { p <- fn }

func (p posts) next(t *testing.T) {
	t.Helper()
	select {
	case fn := <-p:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("no post arrived")
	}
}

func mountA() []projectplugin.Mount {
	return []projectplugin.Mount{{ID: "a", Name: "a", Path: "/a"}}
}

func listingsAB() map[string][]fsplugin.Entry {
	return map[string][]fsplugin.Entry{
		"/a": {
			{Name: "b", Path: "/a/b", Dir: true},
			{Name: "z", Path: "/a/z", Dir: true},
			{Name: "f.md", Path: "/a/f.md"},
		},
		"/a/b": {
			{Name: "c.md", Path: "/a/b/c.md"},
		},
	}
}
