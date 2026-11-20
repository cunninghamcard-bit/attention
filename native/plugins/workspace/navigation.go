package workspace

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

// Open shows path in the workspace (reusing an open tab for it, or in the
// active tab; in a new tab when newTab is true) and applies nav when given.
func (ws *Workspace) Open(path string, nav *Nav, newTab bool) {
	ws.openIn(path, nav, newTab)
}

// OpenBeside shows path as Open does, but in a new tab rather than in the
// active one, as a click in the file tree does.
func (ws *Workspace) OpenBeside(path string) {
	ws.openAddress(ws.addressOf(path), path, OpenOptions{KeepActive: true})
}

// OpenTab shows the page of kind (an address-less tab type such as
// terminal): its open tab, or a new one.
func (ws *Workspace) OpenTab(kind string, o OpenOptions) error {
	_, err := ws.openTab(kind, o)
	return err
}

// OpenResource shows address in the workspace (as Open does for a path).
func (ws *Workspace) OpenResource(address string, o OpenOptions) error {
	_, err := ws.openResource(address, o)
	return err
}

// OpenSplit shows address beside the focused card (RFC 0006 §7.3): the
// tab that shows it already, else a new tab in the card to the right,
// splitting the focused card when none is there.
func (ws *Workspace) OpenSplit(address string, o OpenOptions) error {
	if ws.showing(address, o.Kind) {
		return ws.OpenResource(address, o)
	}
	ws.recordLayout()
	if g := ws.adjacent(ws.activePane(), "right"); g != nil {
		ws.activeGroup = g
	} else if len(ws.groups()) < maxCards {
		ws.activeGroup = ws.splitGroup(ws.activePane(), vertical, false)
	}
	o.NewTab = true
	_, err := ws.openResource(address, o)
	ws.changed()
	return err
}

// OpenSplitPath shows path beside the focused card in a right split.
func (ws *Workspace) OpenSplitPath(path string) {
	_ = ws.OpenSplit(ws.addressOf(path), OpenOptions{})
}

// CanUndoLayout reports whether a previous layout snapshot can be restored.
func (ws *Workspace) CanUndoLayout() bool { return ws.layoutHist != nil && ws.layoutHist.CanUndo() }

// CanRedoLayout reports whether an undone layout snapshot can be reapplied.
func (ws *Workspace) CanRedoLayout() bool { return ws.layoutHist != nil && ws.layoutHist.CanRedo() }

// UndoLayout restores the previous workspace layout snapshot.
func (ws *Workspace) UndoLayout() bool {
	if ws.layoutHist == nil {
		return false
	}
	prev, ok := ws.layoutHist.Undo(ws.snapshot())
	if !ok {
		return false
	}
	ws.applyLayoutSnapshot(prev)
	return true
}

// RedoLayout reapplies the most recently undone workspace layout snapshot.
func (ws *Workspace) RedoLayout() bool {
	if ws.layoutHist == nil {
		return false
	}
	next, ok := ws.layoutHist.Redo(ws.snapshot())
	if !ok {
		return false
	}
	ws.applyLayoutSnapshot(next)
	return true
}

func (ws *Workspace) recordLayout() {
	if ws.layoutHist == nil {
		return
	}
	ws.layoutHist.Record(ws.snapshot())
}

func (ws *Workspace) applyLayoutSnapshot(snap session) {
	for _, g := range ws.allGroups() {
		for _, t := range g.tabs {
			if !t.empty {
				ws.release(t)
				if t.hold != nil {
					t.hold()
					t.hold = nil
				}
			}
		}
	}
	ws.root = ws.newItem()
	ws.items = []*node{ws.root}
	ws.activeGroup = nil
	ws.recentFiles = snap.RecentFiles
	ws.restorePins(snap.Pinned)
	ws.reopen(&snap)
	ws.changed()
}

// open shows path (see openAddress) and applies nav when given.
func (ws *Workspace) open(path string, nav *Nav) *tab {
	return ws.openIn(path, nav, false)
}

// openIn is open; newTab opens it in a new tab even when one shows path.
func (ws *Workspace) openIn(path string, nav *Nav, newTab bool) *tab {
	t, _ := ws.openAddress(ws.addressOf(path), path, OpenOptions{Nav: nav, NewTab: newTab})
	return t
}

// openResource opens a file address, or a web page's (Workspace.OpenResource).
func (ws *Workspace) openResource(address string, o OpenOptions) (*tab, error) {
	if tabtypes.Resourceless(address) {
		return ws.openAddress(address, "", o)
	}
	path, err := ws.pathOf(address)
	if err != nil {
		return nil, err
	}
	return ws.openAddress(ws.addressOf(path), path, o)
}

// showing reports whether a tab in any card shows address, as kind when
// kind is set.
func (ws *Workspace) showing(address, kind string) bool {
	for _, g := range ws.allGroups() {
		for _, t := range g.tabs {
			if !t.empty && t.address == address && (kind == "" || t.kind == kind) {
				return true
			}
		}
	}
	return false
}

// pathOf is the file a file address names.
func (ws *Workspace) pathOf(address string) (string, error) {
	return projectplugin.PathOf(ws.mounts, address)
}

// openAddress opens path, whose canonical address is address, as
// attention's Workspace.openFile: a tab anywhere that shows it already is
// revealed; else the active tab navigates to it, keeping where it was in
// its history (WorkspaceLeaf.recordHistory); newTab opens it in a new item
// after the shown one instead (getLeaf("tab")).
func (ws *Workspace) openAddress(address, path string, opts OpenOptions) (*tab, error) {
	if opts.Kind != "" {
		if _, ok := ws.tabTypes.Claim(address, opts.Kind); !ok {
			return nil, fmt.Errorf("no tab type of kind %q opens %q", opts.Kind, address)
		}
	}
	nav, newTab := opts.Nav, opts.NewTab
	st := histState{address: address, path: path, kind: opts.Kind, nav: nav}
	if !newTab {
		kind := ""
		if tt, ok := ws.tabTypes.Claim(address, opts.Kind); ok {
			kind = tt.Kind
		}
		// The focused card first, then the shown item's, so their tab
		// wins over another item's.
		gs := append(ws.groups(), ws.allGroups()...)
		focus := ws.activePane()
		for i, g := range gs {
			if g == focus {
				gs[0], gs[i] = gs[i], gs[0]
			}
		}
		for _, g := range gs {
			for i, o := range g.tabs {
				if !o.empty && o.kind == kind && o.address == address {
					g.active = i
					ws.selectGroup(g)
					if nav != nil {
						o.nav = nav
						o.navRev++
					}
					ws.changed()
					return o, nil
				}
			}
		}
		if it := ws.pinnedEntry(cmp.Or(path, address)); it != nil && opts.Kind == "" {
			ws.showItem(it)
			if o := ws.activeTab(); o != nil && o.address == address {
				if nav != nil {
					o.nav = nav
					o.navRev++
				}
				return o, nil
			}
		}
	}
	p := ws.activePane()
	// A pinned tab keeps its file: another one opens in a tab of its own.
	if cur := p.current(); cur != nil && !newTab && !(opts.KeepActive && !cur.empty) && !ws.isPinned(ws.root) {
		if !cur.empty {
			cur.record()
		}
		ws.show(cur, st)
		return cur, nil
	}
	t := &tab{ws: ws}
	ws.place(t)
	ws.show(t, st)
	return t, nil
}

// show makes t show st: its old type lets go of it and its old address is
// released, and it takes a new id, so the type that claims it starts afresh.
func (ws *Workspace) show(t *tab, st histState) {
	ws.release(t)
	if t.hold != nil {
		t.hold()
	}
	ws.nextTab++
	t.id = ws.nextTab
	t.empty = false
	t.address, t.path, t.wantKind = st.address, st.path, st.kind
	t.title = filepath.Base(st.path)
	t.kind, t.typeID, t.hold = "", "", nil
	t.nav, t.navRev = st.nav, 0
	if st.nav != nil {
		t.navRev = 1
	}
	if t.page() {
		// Until its type's Title names it.
		t.title = st.kind
		if st.title != "" {
			t.title = st.title
		} else if t.title == "" {
			t.title = st.address
		}
	}
	title := t.title
	ws.claim(t)
	if st.title != "" {
		t.title = title // the title it had there, not its type's guess
	}
	if !t.page() {
		t.hold = ws.res.Hold(st.address)
		if tt, ok := ws.tabTypes.Get(t.typeID); !ok || len(tt.Patterns) > 0 {
			ws.noteRecentFile(st.path)
		}
	}
	ws.changed()
}

// openEntry reopens an entry in a new tab.
func (ws *Workspace) openEntry(entry string) {
	if kind, ok := tabtypes.PageKind(entry); ok {
		_, _ = ws.openTab(kind, OpenOptions{NewTab: true})
		return
	}
	if tabtypes.Resourceless(entry) {
		_, _ = ws.openAddress(entry, "", OpenOptions{NewTab: true})
		return
	}
	ws.openIn(entry, nil, true)
}

// openTab shows the page of kind (Workspace.OpenTab): its tab, or a new one —
// a page never takes the place of the file the active tab shows (dsh's openTab).
func (ws *Workspace) openTab(kind string, o OpenOptions) (*tab, error) {
	o.Kind = kind
	address := tabtypes.PageAddress(kind)
	if !o.NewTab {
		for _, g := range ws.allGroups() {
			for i, t := range g.tabs {
				if t.address == address && t.kind == kind {
					g.active = i
					ws.selectGroup(g)
					ws.changed()
					return t, nil
				}
			}
		}
	}
	if cur := ws.activePane().current(); cur == nil || !cur.empty {
		o.NewTab = true // a new tab, unless the active one is new
	}
	return ws.openAddress(address, "", o)
}

// goHistory moves t delta steps through its history (WorkspaceLeaf.goHistory).
func (ws *Workspace) goHistory(t *tab, delta int) {
	if t == nil || t.empty {
		return
	}
	next, moved := t.state(), false
	for ; delta > 0 && len(t.forward) > 0; delta-- {
		st := t.forward[len(t.forward)-1]
		t.forward = t.forward[:len(t.forward)-1]
		t.back = append(t.back, next)
		next, moved = st, true
	}
	for ; delta < 0 && len(t.back) > 0; delta++ {
		st := t.back[len(t.back)-1]
		t.back = t.back[:len(t.back)-1]
		t.forward = append(t.forward, next)
		next, moved = st, true
	}
	if moved {
		ws.show(t, next)
	}
}

// handlePathMoved migrates open tabs and recent files when a file or directory
// is renamed or moved across projects, preserving tab IDs so editors keep
// their buffers and scroll state (RFC 0008 §7.2).
func (ws *Workspace) handlePathMoved(ev projectplugin.PathMoved) {
	oldPath := filepath.Clean(ev.OldPath)
	newPath := filepath.Clean(ev.NewPath)
	if oldPath == "" || newPath == "" || oldPath == newPath {
		return
	}
	changed := false
	for _, g := range ws.allGroups() {
		for _, t := range g.tabs {
			if t.empty || t.path == "" {
				continue
			}
			next, ok := rewritePath(t.path, oldPath, newPath, ev.IsDir)
			if !ok {
				continue
			}
			t.path = next
			t.address = ws.addressOf(next)
			t.title = filepath.Base(next)
			if t.hold != nil {
				t.hold()
			}
			t.hold = ws.res.Hold(t.address)
			changed = true
		}
	}
	for i, p := range ws.recentFiles {
		if next, ok := rewritePath(p, oldPath, newPath, ev.IsDir); ok {
			ws.recentFiles[i] = next
			changed = true
		}
	}
	if changed {
		ws.changed()
	}
}

// handlePathDeleted closes open tabs and prunes recent files matching a trashed
// or deleted path (or any file inside a deleted directory).
func (ws *Workspace) handlePathDeleted(ev projectplugin.PathDeleted) {
	target := filepath.Clean(ev.Path)
	if target == "" {
		return
	}
	var toClose []*tab
	for _, g := range ws.allGroups() {
		for _, t := range g.tabs {
			if t.empty || t.path == "" {
				continue
			}
			if matchesPath(t.path, target, ev.IsDir) {
				toClose = append(toClose, t)
			}
		}
	}
	ws.recentFiles = slices.DeleteFunc(ws.recentFiles, func(p string) bool {
		return matchesPath(p, target, ev.IsDir)
	})
	if len(toClose) > 0 {
		ws.closeTabs(toClose)
	}
}

func rewritePath(path, oldPath, newPath string, isDir bool) (string, bool) {
	clean := filepath.Clean(path)
	if clean == oldPath {
		return newPath, true
	}
	if !isDir {
		return "", false
	}
	prefix := oldPath + string(filepath.Separator)
	if suffix, ok := strings.CutPrefix(clean, prefix); ok {
		return filepath.Join(newPath, suffix), true
	}
	return "", false
}

func matchesPath(path, target string, isDir bool) bool {
	clean := filepath.Clean(path)
	if clean == target {
		return true
	}
	return isDir && strings.HasPrefix(clean, target+string(filepath.Separator))
}
