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
	"github.com/egoist/mygo"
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

const (
	// PanelID is the Files panel's slot id.
	PanelID = "file-explorer"
	// treeRowHeight is a file tree row's compact height.
	treeRowHeight float32 = 26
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
			ID: PanelID, Title: "Project", Icon: icon.Folder.SVG(), Dock: slots.Context, Order: 0,
			Heading: tr.heading, Actions: tr.actions,
			View:  func(c *ui.Context, _ slots.PanelProps) { tr.view(c) },
			State: tr.state, Restore: tr.restore,
		})
		reveal := func() { lyt.RevealPanel(PanelID) }
		offSection := sl.RegisterSettingsSection(slots.SettingsSection{ID: "file", Title: "Files and links", Icon: auiicon.Must("folder-cog"), Order: 10,
			Keywords: []string{"Projects", "mount"},
			View:     func(c *ui.Context) { tr.folders(c, project.RemoveMount) }})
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
		return tr.rows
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
	return tr.rows
}

func (tr *Tree) view(c *ui.Context) {
	t := c.Theme()
	ws := tr.ws
	current := ""
	if ws != nil {
		current = ws.ActivePath()
	}
	tr.follow(current)
	ui.Column(c).Fill().Children(func() {
		if !tr.mountsLoaded {
			ui.Box(c).Padding(10, 12).Children(func() {
				skeleton.Skeleton(c, skeleton.SkeletonProps{Label: "Loading the projects", Lines: 4})
			})
			return
		}
		tr.contextBanner(c)
		rows := tr.treeRows()
		if len(rows) == 0 {
			title, desc := "No projects yet", "Add a folder to browse its files here."
			if len(tr.mounts) > 0 || tr.otherDir != "" {
				title, desc = "Empty folder", "No files in this directory."
			}
			ui.Box(c).Padding(20, 12).Children(func() {
				emptystate.EmptyState(c.Key("filetree:empty"), emptystate.EmptyStateProps{
					Title:       title,
					Description: desc,
					IconKey:     "folder",
					Icon:        func() ui.Element { return ui.Icon(c, icon.Folder.SVG()).Size(20, 20) },
				})
			})
			return
		}
		app := tr.app.Settings()
		ui.List(c, nil, len(rows), func(i int) {
			r := rows[i]
			e := r.entry
			selected := !e.Dir && e.Path == current
			row := aui.SideRow(c, aui.SideRowProps{Key: e.Path, Selected: selected, Depth: r.depth, Height: treeRowHeight, Guides: app.ShowGuides})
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
				tooltip.Tooltip(c, row, tooltip.TooltipProps{Text: ws.Display(e.Path)})
			}
			rowCopy := r
			row.ContextMenu(func(menu *ui.Menu) { tr.entryMenu(menu, rowCopy) })
			row.Children(func() {
				if e.Dir {
					d := tr.dirs[e.Path]
					open := d != nil && d.expanded
					if !tr.app.Icons().Show {
						aui.Disclosure(c, open, 12)
					} else {
						tr.app.Icons().Render(c, e.Name, true, open, t.Dark, 15)
					}
				} else {
					if !tr.app.Icons().Show {
						ui.Box(c).Width(12).Shrink(0)
					} else {
						tr.app.Icons().Render(c, e.Name, false, false, t.Dark, 15)
					}
				}
				label := ui.Text(c, e.Name).SingleLine().Ellipsis("…").Shrink(1).FontSize(13).LineHeight(1.35)
				if r.mount != nil {
					label.FontWeight(600).TextColor(t.Text)
				} else if selected {
					label.FontWeight(500)
				}
				if e.Dir {
					if d := tr.dirs[e.Path]; d != nil && d.err != "" {
						tooltip.Tooltip(c, ui.Icon(c, icon.TriangleAlert.SVG()).Size(12, 12).TextColor(t.Warning).Shrink(0), tooltip.TooltipProps{Text: d.err})
					}
				}
			})
		}).Grow(1).FillWidth().Padding(4, 6)
	})
}

// folders is the Files and links tab (FilesSettingTab), which holds only
// the projects: the mounts, each removable, and
// Add project… (workspace:add-folder). The tree follows the project's
// mounts-changed event.
func (tr *Tree) folders(c *ui.Context, remove func(context.Context, string) error) {
	t := c.Theme()
	aui.SettingsSection(c, "Projects", func() {
		if len(tr.mounts) == 0 {
			ui.Text(c, "No projects").FontSize(12).TextColor(t.TextMuted)
		}
		for _, m := range tr.mounts {
			id := m.ID
			aui.PreferenceRow(c, m.Name, m.Path, func() {
				tr.swatches(c, m)
				if button.Button(c, button.ButtonProps{Variant: button.ButtonSecondary, LabelKey: "Remove",
					Children: func() { ui.Text(c, "Remove") }}).Clicked() {
					go func() {
						if err := remove(tr.ctx, id); err != nil && tr.ctx.Err() == nil {
							tr.fail("Project", err.Error())
						}
					}()
				}
			})
		}
	})
	add := button.Button(c, button.ButtonProps{Variant: button.ButtonSecondary, LabelKey: "Add project…", Children: func() {
		ui.Icon(c, auiicon.Must("folder-plus")).Size(16, 16)
		ui.Text(c, "Add project…")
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
func (tr *Tree) contextBanner(c *ui.Context) {
	t := c.Theme()
	if tr.isBrowsingOther() {
		backLabel := "Back to active"
		if am, ok := tr.mountByPath(tr.activeMount); ok {
			backLabel = "Back to " + am.Name
		} else if tr.active != "" {
			backLabel = "Back to Other"
		}
		ui.Row(c).Key("filetree:browsing-banner").FillWidth().Padding(4, 10).Gap(6).AlignItems(ui.Center).Children(func() {
			label := "All projects"
			if bm, ok := tr.shownMount(); ok {
				label = "Browsing " + bm.Name
			}
			ui.Text(c, label).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if button.Button(c.Key("filetree:back-active"), button.ButtonProps{
				Variant: button.ButtonGhost, Size: button.ButtonSm,
				Children: func() { ui.Text(c, backLabel).FontSize(11) },
			}).Clicked() {
				tr.backToActive()
			}
		})
		return
	}
	if tr.otherDir != "" && !tr.browsingPinned {
		dir := tr.otherDir
		ui.Row(c).Key("filetree:other-banner").FillWidth().Padding(4, 10).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Outside workspace").FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if button.Button(c.Key("filetree:add-as-project"), button.ButtonProps{
				Variant: button.ButtonSecondary, Size: button.ButtonSm,
				Children: func() { ui.Text(c, "Add as project").FontSize(11) },
			}).Clicked() {
				tr.addAsProject(dir)
			}
		})
	}
}

// heading is the section's header: a clickable project switcher popover
// showing the currently browsed project (or Other / Projects).
func (tr *Tree) heading(c *ui.Context) {
	t := c.Theme()
	m, hasMount := tr.shownMount()
	title := "Projects"
	switch {
	case hasMount:
		title = m.Name
	case tr.otherDir != "" && !tr.browsingPinned:
		title = "Other · " + filepath.Base(tr.otherDir)
	}
	trigger := ui.Row(c).Key("filetree:switcher-trigger").Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if hasMount {
		cm := m
		trigger.ContextMenu(func(menu *ui.Menu) { tr.colorMenu(menu, cm) })
	}
	trigger.Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		ui.Icon(c, icon.ChevronDown.SVG()).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
	})
	if trigger.Clicked() {
		tr.switcherOpen = !tr.switcherOpen
	}
	popover.Popover(c.Key("filetree:switcher"), trigger, &tr.switcherOpen, popover.PopoverProps{
		Label: "Switch project",
		Panel: func(panel ui.Element) ui.Element { return panel.MinWidth(180).Padding(4) },
		Content: func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, proj := range tr.mounts {
					p := proj
					selected := hasMount && m.Path == p.Path
					row := aui.SideRow(c, aui.SideRowProps{Key: "sw:" + p.ID, Selected: selected, Height: 28})
					if row.Clicked() {
						tr.browseProject(p.Path)
						tr.switcherOpen = false
					}
					row.Children(func() {
						ui.Text(c, p.Name).FontSize(12).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					})
				}
				allSelected := !hasMount && tr.otherDir == ""
				allRow := aui.SideRow(c, aui.SideRowProps{Key: "sw:all", Selected: allSelected, Height: 28})
				if allRow.Clicked() {
					tr.browseProject("")
					tr.switcherOpen = false
				}
				allRow.Children(func() {
					ui.Text(c, "All projects").FontSize(12).TextColor(t.TextMuted)
				})
			})
		},
	})
}

// actions are the section's Add project… and Collapse all.
func (tr *Tree) actions(c *ui.Context) {
	allCollapsed := tr.allCollapsed()
	collapseIcon := icon.ChevronsDownUp.SVG()
	collapseTip := "Collapse all"
	if allCollapsed {
		collapseIcon = icon.ChevronsUpDown.SVG()
		collapseTip = "Expand all"
	}
	add := button.Button(c, button.ButtonProps{Label: "Add project…", Variant: button.ButtonGhost, Size: button.ButtonSm,
		Children: func() { ui.Icon(c, auiicon.Must("folder-plus")).Size(14, 14) }}).Width(28).PaddingX(0)
	if add.Clicked() {
		if cmd := tr.act.Lookup("workspace:add-folder"); cmd != nil {
			go func() {
				if _, err := cmd.Run(tr.ctx, actions.Args{Params: map[string]string{}}); err != nil && tr.ctx.Err() == nil {
					tr.fail("Project", err.Error())
				}
			}()
		}
	}
	tooltip.Tooltip(c, add, tooltip.TooltipProps{Text: "Add project…"})
	collapse := button.Button(c, button.ButtonProps{Label: collapseTip, Variant: button.ButtonGhost, Size: button.ButtonSm,
		Children: func() { ui.Icon(c, collapseIcon).Size(14, 14) }}).Width(28).PaddingX(0)
	if collapse.Clicked() {
		tr.toggleCollapseAll(!allCollapsed)
	}
	tooltip.Tooltip(c, collapse, tooltip.TooltipProps{Text: collapseTip})
}

// entryMenu builds the right-click menu for a file, subdirectory, or mount
// row in the file tree (RFC 0008 §7.1 / RFC 0009 Batch 2).
func (tr *Tree) entryMenu(menu *ui.Menu, r treeRow) {
	e := r.entry
	display := e.Path
	if tr.ws != nil {
		display = tr.ws.Display(e.Path)
	}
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
func (tr *Tree) swatches(c *ui.Context, m projectplugin.Mount) {
	t := c.Theme()
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		for _, sw := range projectplugin.Palette {
			col, _ := aui.ParseColor(sw.Color)
			b := ui.ButtonBase(c).Key("swatch:"+m.ID+sw.Color).Label(sw.Name).Size(18, 18).Radius(9).
				Background(col).Cursor(ui.CursorPointer)
			tooltip.Tooltip(c, b, tooltip.TooltipProps{Text: sw.Name})
			if m.Color == sw.Color {
				b.Border(2, t.Text)
			}
			if b.Clicked() {
				tr.setColor(m.ID, sw.Color)
			}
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
}

func isUnder(path, dir string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func debugf(format string, a ...any) {
	if os.Getenv("ATTENTION_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", a...)
	}
}
