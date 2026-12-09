// Package filetree is the file tree UI plugin: the left dock's Files panel
// (attention's file explorer, apps/web/builtin/FileExplorerView.ts), one
// root per mount. It owns its directory watches and refreshes from the fs
// service's changes.
package filetree

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/emptystate"
	"github.com/cunninghamcard-bit/acard-ui/components/popover"
	"github.com/cunninghamcard-bit/acard-ui/components/skeleton"
	"github.com/cunninghamcard-bit/acard-ui/components/tooltip"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/watchq"
	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/layout"
	"github.com/cunninghamcard-bit/attention/native/plugins/notice"
	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/workspace"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
	auiicon "github.com/cunninghamcard-bit/attention/native/ui/icon"
)

// editKind is what the tree's inline editor is for.
type editKind int

const (
	// PanelID is the Files panel's slot id.
	PanelID = "file-explorer"
	// treeRowHeight is a file tree row's compact height.
	treeRowHeight float32 = 26

	// The inline editor: a new file or folder, or a rename.
	editNewFile editKind = iota
	editNewFolder
	editRename
)

// Plugin registers the Files panel while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   "filetree",
	Inject: []string{"shell", "slots", "layout", "workspace", "fs", "project", "actions", "appearance", "notice"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh      *shell.Shell
			sl      *slots.Registry
			lyt     *layout.Layout
			ws      *workspace.Workspace
			fs      fsplugin.FS
			project projectplugin.Project
			act     *actions.Service
			app     *appearance.Appearance
			nt      *notice.Service
		)
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("slots", &sl); err != nil {
			return err
		}
		if err := rctx.Use("layout", &lyt); err != nil {
			return err
		}
		if err := rctx.Use("workspace", &ws); err != nil {
			return err
		}
		if err := rctx.Use("fs", &fs); err != nil {
			return err
		}
		if err := rctx.Use("project", &project); err != nil {
			return err
		}
		if err := rctx.Use("actions", &act); err != nil {
			return err
		}
		if err := rctx.Use("appearance", &app); err != nil {
			return err
		}
		if err := rctx.Use("notice", &nt); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		tr := newTree(ctx, fs, sh.Update)
		tr.ws = ws
		tr.act = act
		tr.app = app
		tr.project = project
		tr.notify = nt

		reloadMounts := func() {
			go func() {
				ms, err := project.Mounts(ctx)
				if err != nil {
					if ctx.Err() == nil {
						sh.Update(func() { tr.mountsLoaded = true })
						tr.fail("Failed to load projects", err.Error())
					}
					return
				}
				sh.Update(func() { tr.setMounts(ms) })
			}()
		}
		reloadMounts()
		rctx.On(projectplugin.MountsChangedEvent, func(context.Context, ...any) (any, error) {
			reloadMounts()
			return nil, nil
		})
		rctx.On(fsplugin.ChangedEvent, func(_ context.Context, args ...any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			b, err := fsplugin.DecodeBatch(args[0])
			if err != nil {
				return nil, err
			}
			sh.Update(func() { tr.applyBatch(b) })
			return nil, nil
		})
		rctx.On(fsplugin.WatchErrorEvent, func(_ context.Context, args ...any) (any, error) {
			if len(args) > 0 {
				tr.warn("File watcher", fmt.Sprint(args[0]))
			}
			return nil, nil
		})

		off := sl.RegisterPanel(slots.Panel{
			ID: PanelID, Title: "Project", Icon: icon.Folder.SVG(), Dock: slots.Context, Order: 0, Weight: 3,
			Heading: tr.heading, Actions: tr.actions,
			View:  func(_ slots.PanelProps) { tr.view() },
			State: tr.state, Restore: tr.restore,
		})
		reveal := func() { lyt.RevealPanel(PanelID) }
		offSection := sl.RegisterSettingsSection(slots.SettingsSection{ID: "file", Title: "Files and links", Icon: auiicon.Must("folder-cog"), Order: 10,
			Keywords: []string{"Projects", "mount"},
			View:     func() { tr.folders(project.RemoveMount) }})
		offCmd := act.Add(actions.Command{ID: "file-explorer:open", Title: "Open file explorer", Main: reveal, Run: func(ctx context.Context, _ actions.Args) (string, error) {
			return shell.OnMain(ctx, sh, func() (string, error) { reveal(); return "", nil })
		}})
		rctx.Effect(func(context.Context) error {
			offSection()
			offCmd()
			off()
			tr.watches.Close()
			cancel()
			return nil
		})
		return nil
	},
})

// Tree is the panel's state, on the main thread only.
type Tree struct {
	app     *appearance.Appearance
	ctx     context.Context
	fs      fsplugin.FS
	ws      *workspace.Workspace
	act     *actions.Service
	project projectplugin.Project
	notify  *notice.Service
	post    func(func())
	watches *watchq.Queue

	mounts         []projectplugin.Mount
	mountsLoaded   bool
	dirs           map[string]*dirNode
	rows           []treeRow
	rowsDirty      bool
	active         string // the active tab's file, as last followed
	activeMount    string // mount path owning active, "" when none or Other
	browsing       string // mount path currently browsed in the tree, "" for all mounts
	browsingPinned bool   // true when the user manually switched browsing via the switcher
	otherDir       string // parent directory shown for an active file outside every mount
	switcherOpen   bool   // project switcher popover state
	// pendingExpanded are session-restored paths to open once they appear
	// as a mount or in a listing. Restore may run before mounts arrive;
	// we do not stat.
	pendingExpanded map[string]bool
	// edit is the inline editor open in a row: a new file or folder, or a
	// rename (FileExplorerView's inline input), nil for none.
	edit *treeEdit
}

func newTree(ctx context.Context, fs fsplugin.FS, post func(func())) *Tree {
	tr := &Tree{ctx: ctx, fs: fs, post: post, dirs: map[string]*dirNode{}, rowsDirty: true}
	// A refused watch stays counted: collapsing gives it back and
	// expanding again retries it (watchq).
	tr.watches = watchq.New(ctx, fs, post, func(_, msg string) { tr.warn("File watcher", msg) })
	return tr
}

func (tr *Tree) warn(title, msg string) {
	if tr.notify != nil && msg != "" {
		tr.notify.Warning(title, msg)
	}
}

func (tr *Tree) fail(title, msg string) {
	if tr.notify != nil && msg != "" {
		tr.notify.Error(title, msg)
	}
}

func (tr *Tree) setMounts(ms []projectplugin.Mount) {
	keep := map[string]bool{}
	for _, m := range ms {
		keep[m.Path] = true
	}
	// A removed mount gives back its watches.
	for _, m := range tr.mounts {
		if !keep[m.Path] {
			tr.forget(m.Path)
		}
	}
	tr.mounts = ms
	tr.mountsLoaded = true
	for _, m := range ms {
		d := tr.dir(m.Path)
		if !d.expanded {
			d.expanded = true
			tr.loadDir(d)
		}
	}
	if tr.browsingPinned && tr.browsing != "" && !keep[tr.browsing] {
		tr.browsingPinned = false
		tr.browsing = ""
	}
	tr.applyPending()
	tr.syncMountsAfterChange()
	tr.rowsDirty = true
}

// forget drops root and the directories under it, unwatching them.
func (tr *Tree) forget(root string) {
	for p, d := range tr.dirs {
		if p == root || isUnder(p, root) {
			if d.watched {
				tr.watches.Unwatch(p)
			}
			delete(tr.dirs, p)
		}
	}
}

func (tr *Tree) dir(path string) *dirNode {
	d, ok := tr.dirs[path]
	if !ok {
		d = &dirNode{path: path}
		tr.dirs[path] = d
	}
	return d
}

func (tr *Tree) state() json.RawMessage {
	seen := map[string]bool{}
	expanded := []string{}
	for p, d := range tr.dirs {
		if d.expanded {
			expanded = append(expanded, p)
			seen[p] = true
		}
	}
	for p := range tr.pendingExpanded {
		if !seen[p] {
			expanded = append(expanded, p)
		}
	}
	sort.Strings(expanded)
	data, _ := json.Marshal(savedState{Expanded: expanded})
	return data
}

// restore remembers expanded paths until those directories become known.
func (tr *Tree) restore(data json.RawMessage) {
	var st savedState
	if json.Unmarshal(data, &st) != nil {
		return
	}
	tr.pendingExpanded = map[string]bool{}
	for _, p := range st.Expanded {
		if p != "" {
			tr.pendingExpanded[p] = true
		}
	}
	tr.applyPending()
}

func (tr *Tree) applyPending() {
	for _, m := range tr.mounts {
		tr.expandIfPending(m.Path)
	}
	for _, d := range tr.dirs {
		for _, e := range d.entries {
			if e.Dir {
				tr.expandIfPending(e.Path)
			}
		}
	}
}

// expandIfPending opens a restored path that has just become known, as a
// user toggle would: loadDir lists and watches it.
func (tr *Tree) expandIfPending(path string) {
	if !tr.pendingExpanded[path] {
		return
	}
	delete(tr.pendingExpanded, path)
	d := tr.dir(path)
	if d.expanded {
		return
	}
	d.expanded = true
	tr.loadDir(d)
	tr.rowsDirty = true
}

// loadDir lists d on a goroutine; an expanded, loaded directory is watched.
func (tr *Tree) loadDir(d *dirNode) {
	if d.loading {
		d.dirty = true
		return
	}
	d.loading = true
	path := d.path
	start := time.Now()
	go func() {
		entries, err := tr.fs.List(tr.ctx, path)
		tr.post(func() {
			debugf("tree: listed %s (%d entries) in %s", path, len(entries), time.Since(start))
			if tr.dirs[path] != d {
				return // forgotten meanwhile (its mount was removed)
			}
			d.loading = false
			if err != nil {
				d.err = err.Error()
				d.entries = nil
			} else {
				d.err = ""
				d.entries = entries
				d.loaded = true
				for _, e := range entries {
					if e.Dir {
						tr.expandIfPending(e.Path)
					}
				}
				// A restored child this listing lacks is gone: forget it,
				// or the session keeps it forever.
				for p := range tr.pendingExpanded {
					if filepath.Dir(p) == path {
						delete(tr.pendingExpanded, p)
					}
				}
			}
			if d.expanded && !d.watched && err == nil {
				d.watched = true
				tr.watches.Watch(path)
			}
			tr.rowsDirty = true
			if d.dirty {
				d.dirty = false
				tr.loadDir(d)
			}
		})
	}()
}

func (tr *Tree) toggleDir(path string) {
	d := tr.dir(path)
	d.expanded = !d.expanded
	if d.expanded {
		tr.loadDir(d) // lists, or refreshes what changed while collapsed; watches once listed
	} else if d.watched {
		d.watched = false
		tr.watches.Unwatch(path)
	}
	tr.rowsDirty = true
}

func (tr *Tree) allCollapsed() bool {
	for _, d := range tr.dirs {
		if d.expanded {
			return false
		}
	}
	return true
}

func (tr *Tree) toggleCollapseAll(collapse bool) {
	if collapse {
		for _, d := range tr.dirs {
			if d.expanded {
				d.expanded = false
				if d.watched {
					d.watched = false
					tr.watches.Unwatch(d.path)
				}
			}
		}
	} else {
		for _, m := range tr.mounts {
			d := tr.dir(m.Path)
			if !d.expanded {
				d.expanded = true
				tr.loadDir(d)
			}
		}
	}
	tr.rowsDirty = true
}

// applyBatch lists again the expanded directories a change touched.
func (tr *Tree) applyBatch(b fsplugin.Batch) {
	seen := map[string]bool{}
	for _, c := range b.Changes {
		dir := filepath.Dir(c.Path)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if d := tr.dirs[dir]; d != nil && d.loaded && d.expanded {
			tr.loadDir(d)
		}
	}
}

func (tr *Tree) treeRows() []treeRow {
	if !tr.rowsDirty {
		return tr.rows
	}
	tr.rows = tr.rows[:0]
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		d := tr.dirs[dir]
		if d == nil || !d.expanded {
			return
		}
		for _, e := range d.entries {
			tr.rows = append(tr.rows, treeRow{depth: depth, entry: e})
			if e.Dir {
				walk(e.Path, depth+1)
			}
		}
	}
	if tr.otherDir != "" && !tr.browsingPinned {
		walk(tr.otherDir, 0)
		tr.rowsDirty = false
		return tr.editRowInto(tr.rows)
	}
	for i := range tr.mounts {
		m := &tr.mounts[i]
		switch {
		case tr.browsing == "":
			tr.rows = append(tr.rows, treeRow{depth: 0, entry: fsplugin.Entry{Name: m.Name, Path: m.Path, Dir: true}, mount: m})
			walk(m.Path, 1)
		case m.Path == tr.browsing:
			walk(m.Path, 0)
		}
	}
	tr.rowsDirty = false
	return tr.editRowInto(tr.rows)
}

// editRowInto places the inline editor in rows: a rename takes its own row's
// place, and a new entry goes first in its directory, at the depth of that
// directory's other rows.
func (tr *Tree) editRowInto(rows []treeRow) []treeRow {
	e := tr.edit
	if e == nil {
		return rows
	}
	if e.kind == editRename {
		if i := slices.IndexFunc(rows, func(r treeRow) bool { return r.entry.Path == e.path }); i >= 0 {
			rows[i].edit = e
		}
		return rows
	}
	at, depth := -1, 0
	for i, r := range rows {
		if r.entry.Dir && r.entry.Path == e.dir {
			at, depth = i+1, r.depth+1
			continue
		}
		if isUnder(r.entry.Path, e.dir) && (at < 0 || i < at) {
			at, depth = i, r.depth
		}
	}
	if at < 0 {
		// The directory has no row: the editor goes last, where it is shown
		// even if it is not where the entry will land.
		at, depth = len(rows), 0
	}
	row := treeRow{depth: depth, entry: fsplugin.Entry{Path: filepath.Join(e.dir, e.name), Dir: e.kind == editNewFolder}, edit: e}
	out := make([]treeRow, 0, len(rows)+1)
	out = append(append(append(out, rows[:at]...), row), rows[at:]...)
	return out
}

func (tr *Tree) view() {
	c := ui.Current()
	t := c.Theme()
	ws := tr.ws
	current := ""
	if ws != nil {
		current = ws.ActivePath()
	}
	tr.follow(current)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !tr.mountsLoaded {
			ui.Box().Style(s.Padding(10, 12)).Children(func() {
				skeleton.Skeleton(skeleton.SkeletonProps{Label: "Loading the projects", Lines: 4})
			})
			return
		}
		tr.contextBanner()
		rows := tr.treeRows()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(rows) == 0 {
			title, desc := "No projects yet", "Add a folder to browse its files here."
			if len(tr.mounts) > 0 || tr.otherDir != "" {
				title, desc = "Empty folder", "No files in this directory."
			}
			ui.Box().Style(s.Padding(20, 12)).Children(func() {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				emptystate.EmptyState(c.Key("filetree:empty"), emptystate.EmptyStateProps{
					Title:       title,
					Description: desc,
					IconKey:     "folder",
					Icon:        func() ui.Element { return ui.Icon(icon.Folder.SVG()).Size(20, 20) },
				})
			})
			return
		}
		app := tr.app.Settings()
		ui.List(nil, len(rows), func(i int) {
			r := rows[i]
			if r.edit != nil {
				tr.editRow(r)
				return
			}
			e := r.entry
			selected := !e.Dir && e.Path == current
			row := aui.SideRow(aui.SideRowProps{Key: e.Path, Selected: selected, Depth: r.depth, Height: treeRowHeight, Guides: app.ShowGuides})
			if row.Clicked() {
				if e.Dir {
					tr.toggleDir(e.Path)
				} else if ws != nil && row.ClickModifiers()&ui.Cmd != 0 {
					// Cmd-click opens the file in a right split for cross-project comparison (RFC 0008 §4.2).
					ws.OpenSplitPath(e.Path)
				} else if ws != nil {
					ws.OpenBeside(e.Path)
				}
			}
			if ws != nil {
				tooltip.Tooltip(row, tooltip.TooltipProps{Text: ws.Display(e.Path)})
			}
			rowCopy := r
			row.ContextMenu(func(menu *ui.Menu) { tr.entryMenu(menu, rowCopy) })
			row.Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if e.Dir {
					d := tr.dirs[e.Path]
					open := d != nil && d.expanded
					if !tr.app.Icons().Show {
						aui.Disclosure(open, 12)
					} else {
						tr.app.Icons().Render(e.Name, true, open, t.Dark, 15)
					}
				} else {
					if !tr.app.Icons().Show {
						ui.Box().Style(s.Width(12), s.NoShrink(true))
					} else {
						tr.app.Icons().Render(e.Name, false, false, t.Dark, 15)
					}
				}
				label := ui.Text(e.Name).Style(s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.FontSize(13), s.LineHeight(1.35))
				if r.mount != nil {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					label.FontWeight(600).TextColor(s.Palette.Text)
				} else if selected {
					// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
					label.FontWeight(500)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if e.Dir {
					if d := tr.dirs[e.Path]; d != nil && d.err != "" {
						tooltip.Tooltip(ui.Icon(icon.TriangleAlert.SVG()).Size(12, 12).Style(s.TextColor(s.Palette.Warning), s.NoShrink(true)), tooltip.TooltipProps{Text: d.err})
					}
				}
			})
		}).Style(s.Grow(1), s.Width(s.Fill), s.Padding(4, 6))
	})
}

// editRow draws the inline editor in the row it stands in: a new entry's own
// row, or the row a rename turns into a field. It writes nothing itself:
// Enter commits and Escape gives up, as attention's inline input does.
//
// Not Arc's inline edit: that one is a display the person presses to turn into
// a field, at the title's size and rise, where a new entry has no name to show
// and the tree's rows are a compact 26 DIPs.
func (tr *Tree) editRow(r treeRow) {
	c := ui.Current()
	tok := tokens.TokensOf()
	e := r.edit
	row := aui.SideRow(aui.SideRowProps{Key: "filetree:edit:" + e.key(), Depth: r.depth, Height: treeRowHeight})
	row.Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep e.name in a *ui.Signal and pass it
		// TODO(mygo 1.0): .Radius(tok.RadiusControl) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(tok.BorderStrong) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(tok.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(tok.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .PlaceholderColor(tok.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.PlaceholderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		field := ui.TextInput(&e.name).
			Placeholder(e.placeholder()).Style(s.Grow(1), s.MinWidth(0), s.Height(treeRowHeight-6), s.FontSize(12), s.Padding(0, 6), s.Radius(tok.RadiusControl), s.BorderWidth(1), s.BorderColor(tok.BorderStrong), s.Background(tok.Surface), s.TextColor(tok.Foreground), s.PlaceholderColor(tok.TextMuted))
		field.FocusRing(false).AutoFocus()
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		switch {
		case field.Submitted():
			tr.commitEdit(e)
		case c.Shortcut(0, ui.KeyEscape):
			tr.cancelEdit()
		}
	})
}

// startEdit opens the inline editor: a new file or folder inside dir, or a
// rename of path. A new entry's directory opens, so that its row has a place
// to stand in.
func (tr *Tree) startEdit(kind editKind, dir, path string) {
	e := &treeEdit{kind: kind, dir: dir, path: path}
	if kind == editRename {
		e.name = filepath.Base(path)
	}
	tr.edit = e
	if kind != editRename {
		if d := tr.dir(dir); !d.expanded {
			d.expanded = true
			tr.loadDir(d)
		}
	}
	tr.rowsDirty = true
}

// cancelEdit closes the editor and drops the draft.
func (tr *Tree) cancelEdit() {
	tr.edit = nil
	tr.rowsDirty = true
}

// commitEdit takes the draft: a rename, a new file or folder, or nothing for
// an empty name. The work itself runs on a goroutine, since a view makes no
// disk call.
func (tr *Tree) commitEdit(e *treeEdit) {
	tr.edit = nil
	tr.rowsDirty = true
	name := strings.TrimSpace(e.name)
	if name == "" {
		return
	}
	if strings.ContainsAny(name, `/\`) {
		tr.fail(editTitle(e.kind), "A name cannot contain “/” or “\\”.")
		return
	}
	path := filepath.Join(e.dir, name)
	if e.kind == editRename {
		if path != e.path {
			tr.renameEntry(e.path, path)
		}
		return
	}
	tr.createEntry(e.kind, path)
}

// createEntry writes the new file or folder off the main thread, then lists
// its directory again, and shows a new file in the workspace.
func (tr *Tree) createEntry(kind editKind, path string) {
	dir, folder := filepath.Dir(path), kind == editNewFolder
	go func() {
		if tr.exists(path) {
			tr.fail(editTitle(kind), "“"+filepath.Base(path)+"” already exists.")
			return
		}
		var err error
		switch {
		case folder && tr.fs.Mkdir != nil:
			err = tr.fs.Mkdir(tr.ctx, path)
		case folder:
			err = os.MkdirAll(path, 0o755)
		case tr.fs.Write != nil:
			err = tr.fs.Write(tr.ctx, path, nil)
		default:
			err = os.WriteFile(path, nil, 0o644)
		}
		if err != nil {
			if tr.ctx.Err() == nil {
				tr.fail(editTitle(kind), err.Error())
			}
			return
		}
		tr.post(func() {
			if d := tr.dirs[dir]; d != nil && d.expanded {
				tr.loadDir(d)
			}
			if !folder && tr.ws != nil {
				tr.ws.Open(path, nil, false)
			}
		})
	}()
}

// renameEntry renames through the project service, which refuses to overwrite
// an existing path and emits the move, so that the workspace carries its open
// tabs along (project.MovePath).
func (tr *Tree) renameEntry(src, dst string) {
	if tr.project.MovePath == nil {
		return
	}
	go func() {
		if err := tr.project.MovePath(tr.ctx, src, dst); err != nil {
			if tr.ctx.Err() == nil {
				tr.fail(editTitle(editRename), err.Error())
			}
			return
		}
		tr.post(func() {
			// The directories under a renamed one are keyed by the paths they
			// had: drop them, and list the parent again for the new name.
			tr.forget(src)
			if d := tr.dirs[filepath.Dir(dst)]; d != nil && d.expanded {
				tr.loadDir(d)
			}
		})
	}()
}

// exists reports whether path is taken, through the fs service.
func (tr *Tree) exists(path string) bool {
	if tr.fs.Stat != nil {
		_, err := tr.fs.Stat(tr.ctx, path)
		return err == nil
	}
	_, err := os.Lstat(path)
	return err == nil
}

// openTerminal opens the terminal plugin's tab in dir, or says it is not
// loaded: the terminal is an optional bundle.
func (tr *Tree) openTerminal(dir string) {
	cmd := tr.act.Lookup("terminal:open")
	if cmd == nil {
		tr.warn("Terminal", "The terminal plugin is not loaded.")
		return
	}
	go func() {
		if _, err := cmd.Run(tr.ctx, actions.Args{Params: map[string]string{"path": dir}}); err != nil && tr.ctx.Err() == nil {
			tr.fail("Terminal", err.Error())
		}
	}()
}

// folders is the Files and links tab (FilesSettingTab), which holds only
// the projects: the mounts, each removable, and
// Add project… (workspace:add-folder). The tree follows the project's
// mounts-changed event.
func (tr *Tree) folders(remove func(context.Context, string) error) {
	aui.SettingsSection("Projects", func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(tr.mounts) == 0 {
			ui.Text("No projects").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, m := range tr.mounts {
			id := m.ID
			aui.PreferenceRow(m.Name, m.Path, func() {
				tr.swatches(m)
				if button.Button(button.ButtonProps{Variant: button.ButtonSecondary, LabelKey: "Remove",
					Children: func() { ui.Text("Remove") }}).Clicked() {
					go func() {
						if err := remove(tr.ctx, id); err != nil && tr.ctx.Err() == nil {
							tr.fail("Project", err.Error())
						}
					}()
				}
			})
		}
	})
	add := button.Button(button.ButtonProps{Variant: button.ButtonSecondary, LabelKey: "Add project…", Children: func() {
		ui.Icon(auiicon.Must("folder-plus")).Size(16, 16)
		ui.Text("Add project…")
	}})
	if add.Clicked() {
		if cmd := tr.act.Lookup("workspace:add-folder"); cmd != nil {
			go func() {
				if _, err := cmd.Run(tr.ctx, actions.Args{Params: map[string]string{}}); err != nil && tr.ctx.Err() == nil {
					tr.fail("Project", err.Error())
				}
			}()
		}
	}
}

// follow syncs ActiveProject from the active tab's file and keeps
// BrowsingProject decoupled while the user explicitly browses another project
// (RFC 0008 §4-§5).
func (tr *Tree) follow(current string) {
	if !tr.mountsLoaded {
		return
	}
	activeMount := ""
	if m, _, ok := projectplugin.MountOf(tr.mounts, current); ok {
		activeMount = m.Path
	}
	if current != tr.active {
		tr.active = current
		tr.activeMount = activeMount
		tr.browsingPinned = false
		switch {
		case activeMount != "":
			tr.setOtherDir("")
			tr.browsing = activeMount
			tr.expandAncestors(current, activeMount)
		case current != "":
			tr.browsing = ""
			tr.setOtherDir(filepath.Dir(current))
		default:
			tr.setOtherDir("")
			tr.browsing = ""
		}
		tr.rowsDirty = true
		return
	}
	if activeMount != tr.activeMount {
		tr.activeMount = activeMount
		tr.syncMountsAfterChange()
	}
}

func (tr *Tree) syncMountsAfterChange() {
	if !tr.mountsLoaded {
		return
	}
	activeMount := ""
	if m, _, ok := projectplugin.MountOf(tr.mounts, tr.active); ok {
		activeMount = m.Path
	}
	tr.activeMount = activeMount
	if tr.browsingPinned {
		return
	}
	switch {
	case activeMount != "":
		tr.setOtherDir("")
		tr.browsing = activeMount
		tr.expandAncestors(tr.active, activeMount)
	case tr.active != "":
		tr.browsing = ""
		tr.setOtherDir(filepath.Dir(tr.active))
	default:
		tr.setOtherDir("")
		tr.browsing = ""
	}
	tr.rowsDirty = true
}

func (tr *Tree) expandAncestors(filePath, root string) {
	if filePath == "" || root == "" {
		return
	}
	for dir := filepath.Dir(filePath); dir == root || isUnder(dir, root); dir = filepath.Dir(dir) {
		if d := tr.dir(dir); !d.expanded {
			d.expanded = true
			tr.loadDir(d)
			tr.rowsDirty = true
		}
		if dir == root {
			break
		}
	}
}

func (tr *Tree) setOtherDir(dir string) {
	if tr.otherDir == dir {
		return
	}
	if tr.otherDir != "" {
		if _, _, underMount := projectplugin.MountOf(tr.mounts, tr.otherDir); !underMount {
			tr.forget(tr.otherDir)
		}
	}
	tr.otherDir = dir
	if dir != "" {
		d := tr.dir(dir)
		if !d.expanded {
			d.expanded = true
			tr.loadDir(d)
		}
	}
	tr.rowsDirty = true
}

// browseProject switches the tree to mountPath (or "" for all projects) without
// changing the active file in the center canvas.
func (tr *Tree) browseProject(mountPath string) {
	tr.browsing = mountPath
	tr.browsingPinned = true
	tr.setOtherDir("")
	if mountPath != "" {
		d := tr.dir(mountPath)
		if !d.expanded {
			d.expanded = true
			tr.loadDir(d)
		}
	}
	tr.rowsDirty = true
}

// backToActive restores BrowsingProject to follow ActiveProject (or Other).
func (tr *Tree) backToActive() {
	tr.browsingPinned = false
	tr.syncMountsAfterChange()
}

func (tr *Tree) isBrowsingOther() bool {
	if !tr.browsingPinned {
		return false
	}
	if tr.active == "" {
		return false
	}
	return tr.browsing != tr.activeMount
}

func (tr *Tree) mountByPath(path string) (projectplugin.Mount, bool) {
	i := slices.IndexFunc(tr.mounts, func(m projectplugin.Mount) bool { return m.Path == path })
	if i < 0 {
		return projectplugin.Mount{}, false
	}
	return tr.mounts[i], true
}

// shownMount is the mount currently browsed by the tree, false when showing
// every mount or an Other single-folder view.
func (tr *Tree) shownMount() (projectplugin.Mount, bool) {
	if tr.otherDir != "" && !tr.browsingPinned {
		return projectplugin.Mount{}, false
	}
	return tr.mountByPath(tr.browsing)
}

func (tr *Tree) addAsProject(dir string) {
	if dir == "" || tr.project.AddMount == nil {
		return
	}
	go func() {
		if _, err := tr.project.AddMount(tr.ctx, dir); err != nil && tr.ctx.Err() == nil {
			tr.fail("Project", err.Error())
		}
	}()
}

// contextBanner shows either the "Browsing B · Back to A" bar when detached
// from ActiveProject, or the "Add as project" bar for Other files.
func (tr *Tree) contextBanner() {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if tr.isBrowsingOther() {
		backLabel := "Back to active"
		if am, ok := tr.mountByPath(tr.activeMount); ok {
			backLabel = "Back to " + am.Name
		} else if tr.active != "" {
			backLabel = "Back to Other"
		}
		ui.Row().Key("filetree:browsing-banner").Style(s.Width(s.Fill), s.Padding(4, 10), s.Gap(6), s.Align(s.Center)).Children(func() {
			label := "All projects"
			if bm, ok := tr.shownMount(); ok {
				label = "Browsing " + bm.Name
			}
			ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if button.Button(c.Key("filetree:back-active"), button.ButtonProps{
				Variant: button.ButtonGhost, Size: button.ButtonSm,
				Children: func() { ui.Text(backLabel).Style(s.FontSize(11)) },
			}).Clicked() {
				tr.backToActive()
			}
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if tr.otherDir != "" && !tr.browsingPinned {
		dir := tr.otherDir
		ui.Row().Key("filetree:other-banner").Style(s.Width(s.Fill), s.Padding(4, 10), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text("Outside workspace").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			if button.Button(c.Key("filetree:add-as-project"), button.ButtonProps{
				Variant: button.ButtonSecondary, Size: button.ButtonSm,
				Children: func() { ui.Text("Add as project").Style(s.FontSize(11)) },
			}).Clicked() {
				tr.addAsProject(dir)
			}
		})
	}
}

// heading is the section's header: a clickable project switcher popover
// showing the currently browsed project (or Other / Projects).
func (tr *Tree) heading() {
	c := ui.Current()
	m, hasMount := tr.shownMount()
	title := "Projects"
	switch {
	case hasMount:
		title = m.Name
	case tr.otherDir != "" && !tr.browsingPinned:
		title = "Other · " + filepath.Base(tr.otherDir)
	}
	trigger := ui.Row().Key("filetree:switcher-trigger").Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer))
	if hasMount {
		cm := m
		trigger.ContextMenu(func(menu *ui.Menu) { tr.colorMenu(menu, cm) })
	}
	trigger.Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		// The up-down pair, not a chevron: the section header already draws
		// a disclosure triangle beside it, and a second chevron read as the
		// same fold.
		ui.Icon(icon.ChevronsUpDown.SVG()).Size(12, 12).Style(s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})
	// Popover toggles tr.switcherOpen on a press on the trigger itself
	// (Radix's PopoverTrigger), so a toggle here would cancel it out.
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	popover.Popover(c.Key("filetree:switcher"), trigger, &tr.switcherOpen, popover.PopoverProps{
		Label: "Switch project",
		Panel: func(panel ui.Element) ui.Element { return panel.MinWidth(180).Padding(4) },
		Content: func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, proj := range tr.mounts {
					p := proj
					selected := hasMount && m.Path == p.Path
					row := aui.SideRow(aui.SideRowProps{Key: "sw:" + p.ID, Selected: selected, Height: 28})
					if row.Clicked() {
						tr.browseProject(p.Path)
						tr.switcherOpen = false
					}
					row.Children(func() {
						ui.Text(p.Name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					})
				}
				allSelected := !hasMount && tr.otherDir == ""
				allRow := aui.SideRow(aui.SideRowProps{Key: "sw:all", Selected: allSelected, Height: 28})
				if allRow.Clicked() {
					tr.browseProject("")
					tr.switcherOpen = false
				}
				allRow.Children(func() {
					ui.Text("All projects").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		},
	})
}

// actions are the section's Add project… and Collapse all.
func (tr *Tree) actions() {
	allCollapsed := tr.allCollapsed()
	collapseIcon := icon.ChevronsDownUp.SVG()
	collapseTip := "Collapse all"
	if allCollapsed {
		collapseIcon = icon.ChevronsUpDown.SVG()
		collapseTip = "Expand all"
	}
	add := button.Button(button.ButtonProps{Label: "Add project…", Variant: button.ButtonGhost, Size: button.ButtonSm,
		Children: func() { ui.Icon(auiicon.Must("folder-plus")).Size(14, 14) }}).Width(28).PaddingX(0)
	if add.Clicked() {
		if cmd := tr.act.Lookup("workspace:add-folder"); cmd != nil {
			go func() {
				if _, err := cmd.Run(tr.ctx, actions.Args{Params: map[string]string{}}); err != nil && tr.ctx.Err() == nil {
					tr.fail("Project", err.Error())
				}
			}()
		}
	}
	tooltip.Tooltip(add, tooltip.TooltipProps{Text: "Add project…"})
	collapse := button.Button(button.ButtonProps{Label: collapseTip, Variant: button.ButtonGhost, Size: button.ButtonSm,
		Children: func() { ui.Icon(collapseIcon).Size(14, 14) }}).Width(28).PaddingX(0)
	if collapse.Clicked() {
		tr.toggleCollapseAll(!allCollapsed)
	}
	tooltip.Tooltip(collapse, tooltip.TooltipProps{Text: collapseTip})
}

// entryMenu builds the right-click menu for a file, subdirectory, or mount
// row in the file tree (RFC 0008 §7.1 / RFC 0009 Batch 2).
func (tr *Tree) entryMenu(menu *ui.Menu, r treeRow) {
	e := r.entry
	display := e.Path
	if tr.ws != nil {
		display = tr.ws.Display(e.Path)
	}
	tr.editItems(menu, r)
	menu.Separator()
	if r.mount != nil {
		m := *r.mount
		tr.colorMenu(menu, m)
		menu.Separator()
		if menu.Item("Copy absolute path").Chosen() {
			mygo.Clipboard.WriteText(m.Path)
			tr.info("Copied path", m.Path)
		}
		if menu.Item("Reveal in Finder").Chosen() {
			go mygo.Shell.ShowItemInFolder(m.Path)
		}
		if tr.project.RemoveMount != nil {
			menu.Separator()
			if menu.Item("Remove project").Chosen() {
				tr.removeProject(m.ID, m.Name)
			}
		}
		return
	}
	if !e.Dir {
		if tr.ws != nil && menu.Item("Open in split").Chosen() {
			tr.ws.OpenSplitPath(e.Path)
		}
		if tr.project.DuplicatePath != nil && menu.Item("Duplicate").Chosen() {
			tr.duplicateEntry(e.Path)
		}
		menu.Separator()
	}
	if menu.Item("Copy path").Chosen() {
		mygo.Clipboard.WriteText(display)
		tr.info("Copied path", display)
	}
	if menu.Item("Copy absolute path").Chosen() {
		mygo.Clipboard.WriteText(e.Path)
		tr.info("Copied path", e.Path)
	}
	if menu.Item("Reveal in Finder").Chosen() {
		go mygo.Shell.ShowItemInFolder(e.Path)
	}
	if tr.project.DeletePath != nil {
		menu.Separator()
		if menu.Item("Move to Trash").Chosen() {
			tr.trashEntry(e.Path)
		}
	}
}

// editItems is the row menu's writing actions (FileExplorerView's file menu):
// New file and New folder in the row's own directory, or beside the file, and
// Rename of a file or a directory under a mount. A mount's root is not
// renamed: the mount would point at a directory that is no longer there.
func (tr *Tree) editItems(menu *ui.Menu, r treeRow) {
	e := r.entry
	dir := e.Path
	if !e.Dir {
		dir = filepath.Dir(e.Path)
	}
	if menu.Item("New file").Chosen() {
		tr.startEdit(editNewFile, dir, "")
	}
	if menu.Item("New folder").Chosen() {
		tr.startEdit(editNewFolder, dir, "")
	}
	if !e.Dir || r.mount == nil {
		if menu.Item("Rename").Chosen() {
			tr.startEdit(editRename, dir, e.Path)
		}
	}
	if e.Dir {
		if menu.Item("Open in terminal").Chosen() {
			tr.openTerminal(e.Path)
		}
	}
}

func (tr *Tree) info(title, msg string) {
	if tr.notify != nil && msg != "" {
		tr.notify.Info(title, msg)
	}
}

func (tr *Tree) duplicateEntry(path string) {
	if tr.project.DuplicatePath == nil {
		return
	}
	go func() {
		dst, err := tr.project.DuplicatePath(tr.ctx, path)
		if err != nil {
			if tr.ctx.Err() == nil {
				tr.fail("Duplicate failed", err.Error())
			}
			return
		}
		if tr.notify != nil {
			tr.notify.Success("Duplicated", filepath.Base(dst))
		}
		tr.post(func() {
			if d := tr.dirs[filepath.Dir(dst)]; d != nil && d.expanded {
				tr.loadDir(d)
			}
		})
	}()
}

func (tr *Tree) trashEntry(path string) {
	if tr.project.DeletePath == nil {
		return
	}
	go func() {
		if err := tr.project.DeletePath(tr.ctx, path, false); err != nil {
			if tr.ctx.Err() == nil {
				tr.fail("Move to Trash failed", err.Error())
			}
			return
		}
		tr.info("Moved to Trash", filepath.Base(path))
		tr.post(func() {
			if d := tr.dirs[filepath.Dir(path)]; d != nil && d.expanded {
				tr.loadDir(d)
			}
		})
	}()
}

func (tr *Tree) removeProject(id, name string) {
	if tr.project.RemoveMount == nil {
		return
	}
	go func() {
		if err := tr.project.RemoveMount(tr.ctx, id); err != nil {
			if tr.ctx.Err() == nil {
				tr.fail("Remove project failed", err.Error())
			}
			return
		}
		tr.info("Removed project", name)
	}()
}

// colorMenu is a project's Color submenu: the presets, then Default.
func (tr *Tree) colorMenu(menu *ui.Menu, m projectplugin.Mount) {
	menu.Submenu("Color", func(sub *ui.Menu) {
		for _, sw := range projectplugin.Palette {
			if sub.Item(sw.Name).Checked(m.Color == sw.Color).Chosen() {
				tr.setColor(m.ID, sw.Color)
			}
		}
		sub.Separator()
		if sub.Item("Default").Chosen() {
			tr.setColor(m.ID, "")
		}
	})
}

// swatches are a project's preset colors in Settings, the current one
// ringed.
func (tr *Tree) swatches(m projectplugin.Mount) {
	ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		for _, sw := range projectplugin.Palette {
			col, _ := aui.ParseColor(sw.Color)
			// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			b := ui.ButtonBase().Key("swatch:"+m.ID+sw.Color).Label(sw.Name).Size(18, 18).Style(s.Radius(9), s.Background(col), s.Cursor(s.CursorPointer))
			tooltip.Tooltip(b, tooltip.TooltipProps{Text: sw.Name})
			if m.Color == sw.Color {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				b.Border(2, s.Palette.Text)
			}
			b.OnClick(func() {
				tr.setColor(m.ID, sw.Color)
			})
		}
	})
}

// setColor sets a project's color off the main thread; the tree follows
// the mounts-changed event.
func (tr *Tree) setColor(id, color string) {
	if tr.project.SetMountColor == nil {
		return
	}
	go func() {
		if err := tr.project.SetMountColor(tr.ctx, id, color); err != nil && tr.ctx.Err() == nil {
			tr.fail("Project", err.Error())
		}
	}()
}

// savedState is the Files panel's session: which directories are open.
type savedState struct {
	Expanded []string `json:"expanded"`
}

type dirNode struct {
	path     string
	expanded bool
	loaded   bool // listed successfully at least once
	loading  bool
	dirty    bool // a change arrived while loading: list again after
	watched  bool // we hold one watch on it
	entries  []fsplugin.Entry
	err      string
}

type treeRow struct {
	depth int
	entry fsplugin.Entry
	mount *projectplugin.Mount // set on a mount's root row
	edit  *treeEdit            // set on the row an inline editor stands in
}

// treeEdit is the tree's inline editor: a new file or folder inside dir, or
// a rename of the entry at path, drawn in the row it belongs to.
type treeEdit struct {
	kind editKind
	dir  string // the directory a new entry goes into, or a rename's parent
	path string // the entry a rename renames
	name string // the draft, as typed
}

// key identifies the editor's row across frames: the entry it renames, or the
// directory a new entry goes into.
func (e *treeEdit) key() string {
	if e.kind == editRename {
		return e.path
	}
	return e.dir
}

// placeholder is the field's copy while it is empty.
func (e *treeEdit) placeholder() string {
	if e.kind == editNewFolder {
		return "Folder name"
	}
	return "File name"
}

// editTitle is the notice title of an inline edit that failed.
func editTitle(kind editKind) string {
	switch kind {
	case editRename:
		return "Rename failed"
	case editNewFolder:
		return "New folder failed"
	default:
		return "New file failed"
	}
}

func isUnder(path, dir string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func debugf(format string, a ...any) {
	if os.Getenv("ATTENTION_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", a...)
	}
}
