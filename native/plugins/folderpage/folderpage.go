// Package folderpage is the folder page (RFC 0006 §6.5): a directory's tab,
// its entries as cards or as a list, read only. It is new; the TS app has
// no such page. Quiet.md's home folder (src/home.rs, src/home_folder.rs) is
// the model.
package folderpage

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/sortabledatatable"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
	"github.com/cunninghamcard-bit/attention/native/plugins/workspace"
)

const (
	ID = "folder-page"
	// Kind claims a directory's file address: an address does not tell a
	// directory from a file, so a folder page opens by kind (Pages.Open).
	Kind = "folder"

	viewCards = "cards"
	viewList  = "list"

	// configFile keeps the view and the sort every folder page shares
	// (its plugin data, folder-page.json).
	configFile = "folder-page"
)

// Plugin registers the folder page while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "tabTypes", "workspace", "fs", "project", "appearance", "actions", "settings"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh      *shell.Shell
			tt      *tabtypes.Registry
			ws      *workspace.Workspace
			fs      fsplugin.FS
			project projectplugin.Project
			app     *appearance.Appearance
			act     *actions.Service
			set     *settings.Settings
		)
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("tabTypes", &tt); err != nil {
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
		if err := rctx.Use("appearance", &app); err != nil {
			return err
		}
		if err := rctx.Use("actions", &act); err != nil {
			return err
		}
		if err := rctx.Use("settings", &set); err != nil {
			return err
		}
		set.Load(configFile)
		ctx, cancel := context.WithCancel(context.Background())
		ps := New(ctx, fs, ws, app, set, sh.Update)
		off := Register(ps, tt, act, sh, project)
		rctx.Effect(func(context.Context) error {
			off()
			cancel()
			return nil
		})
		return nil
	},
})

// Navigator is what a folder page asks of the workspace.
type Navigator interface {
	OpenResource(address string, o workspace.OpenOptions) error
	OpenBeside(path string)
	Project(path string) (projectplugin.Mount, bool)
	Display(path string) string
}

// Pages are the folder pages, on the main thread only: each tab's page by
// its ID, and the view and the sort every page shares (Quiet.md's
// view_switch), kept in the settings.
type Pages struct {
	ctx   context.Context
	fs    fsplugin.FS
	nav   Navigator
	app   *appearance.Appearance
	set   *settings.Settings
	post  func(func())
	pages map[int]*page
	view  string
	sort  sortabledatatable.SortState
	// gen is the settings' generation the view and the sort were read at;
	// savedView and savedSort are what the settings hold of them.
	gen       int
	savedView string
	savedSort sortabledatatable.SortState
	// roots are where the path of a folder outside every project starts:
	// the folder first opened, kept for the folders entered from it.
	roots map[string]string
	pv    *previews
	md    markdown.Options
	fits  map[fitKey]string
	// borders draws the breadcrumb's separators, which are borders the
	// app's tokens clear.
	borders appearance.Borders
}

// New makes the folder pages; post runs a function on the main thread.
func New(ctx context.Context, fs fsplugin.FS, nav Navigator, app *appearance.Appearance, set *settings.Settings, post func(func())) *Pages {
	ps := &Pages{
		ctx: ctx, fs: fs, nav: nav, app: app, set: set, post: post, gen: -1,
		pages: map[int]*page{},
		view:  viewCards,
		sort:  sortabledatatable.SortState{Key: keyName, Direction: sortabledatatable.SortAscending},
		roots: map[string]string{},
		pv:    newPreviews(ctx, fs, post),
		fits:  map[fitKey]string{},
	}
	ps.md.CodeBlock = func(b *markdown.CodeBlockView) { b.Body() }
	ps.savedView, ps.savedSort = ps.view, ps.sort
	return ps
}

// Open shows dir's folder page: the tab showing it, else in the active tab,
// which keeps where it was in its history, as a click on a folder card
// does; newTab opens it in a new tab.
func (ps *Pages) Open(dir string, newTab bool) error {
	return ps.nav.OpenResource(fsplugin.AbsoluteAddress(dir), workspace.OpenOptions{Kind: Kind, NewTab: newTab})
}

// enter opens dir from the page of from, in the same tab; a folder outside
// every project keeps the start of from's path.
func (ps *Pages) enter(from, dir string) {
	if _, ok := ps.nav.Project(dir); !ok {
		root := from
		if r, ok := ps.roots[from]; ok {
			root = r
		}
		if within(dir, root) {
			ps.roots[dir] = root
		}
	}
	_ = ps.Open(dir, false)
}

// openEntry opens what a card or a row shows: a folder in this tab, a file
// in a tab of its own, as a click in the file tree does.
func (ps *Pages) openEntry(pg *page, e fsplugin.Entry) {
	if e.Dir {
		ps.enter(pg.dir, e.Path)
		return
	}
	ps.nav.OpenBeside(e.Path)
}

// title names a folder tab: its project's name at a project's root.
func (ps *Pages) title(address string) string {
	a, ok := fsplugin.ParseAddress(address)
	switch {
	case !ok:
		return address
	case a.Abs == "":
		return path.Base(a.Rel)
	}
	if m, ok := ps.nav.Project(a.Abs); ok && m.Path == a.Abs {
		return m.Name
	}
	return filepath.Base(a.Abs)
}

// status is the status line: how many entries the folder has.
func (ps *Pages) status(p tabtypes.Props) {
	pg, ok := ps.pages[p.Info.ID]
	if !ok || !pg.listed {
		return
	}
	ui.Text(items(len(pg.entries))).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
}

// sync reads the view and the sort from the settings when they changed:
// a value that is not one of the page's is left as it is.
func (ps *Pages) sync() {
	g := ps.set.Generation()
	if g == ps.gen {
		return
	}
	ps.gen = g
	var view, key string
	var dir sortabledatatable.SortDirection
	if ps.set.Get(configFile, "view", &view) && (view == viewCards || view == viewList) {
		ps.view = view
	}
	if ps.set.Get(configFile, "sortKey", &key) && ps.set.Get(configFile, "sortDirection", &dir) &&
		(key == keyName || key == keyModified || key == keySize) &&
		(dir == sortabledatatable.SortAscending || dir == sortabledatatable.SortDescending) {
		ps.sort = sortabledatatable.SortState{Key: key, Direction: dir}
	}
	ps.savedView, ps.savedSort = ps.view, ps.sort
}

// save writes the view and the sort to the settings when a page changed
// them.
func (ps *Pages) save() {
	if ps.view != ps.savedView {
		ps.set.Set(configFile, "view", ps.view)
	}
	if ps.sort != ps.savedSort {
		ps.set.Set(configFile, "sortKey", ps.sort.Key)
		ps.set.Set(configFile, "sortDirection", ps.sort.Direction)
	}
	ps.savedView, ps.savedSort = ps.view, ps.sort
}

// cliOpen is `folder:open path=<folder> [view=cards|list] [newtab]`: the
// folder's page, as Open; view sets the view every folder page shares.
// path= is found as open's is; the disk is read here, off the main thread.
func (ps *Pages) cliOpen(ctx context.Context, sh *shell.Shell, project projectplugin.Project, a actions.Args) (string, error) {
	target, view := a.Params["path"], a.Params["view"]
	if target == "" {
		return "", fmt.Errorf("Missing required parameter: path")
	}
	if view != "" && view != viewCards && view != viewList {
		return "", fmt.Errorf("Invalid view: %s. Use cards or list.", view)
	}
	ms, err := project.Mounts(ctx)
	if err != nil {
		return "", err
	}
	dir := ""
	for _, p := range projectplugin.Candidates(ms, target, a.Cwd) {
		if e, err := ps.fs.Stat(ctx, p); err == nil && e.Dir {
			dir = p
			break
		}
	}
	if dir == "" {
		return "", fmt.Errorf("Folder %q not found.", target)
	}
	return shell.OnMain(ctx, sh, func() (string, error) {
		if view != "" {
			ps.view = view
			ps.save()
		}
		if err := ps.Open(dir, a.Has("newtab")); err != nil {
			return "", err
		}
		return "Opened: " + ps.nav.Display(dir), nil
	})
}

// Register adds the folder tab type and the folder:open command until off
// is called.
func Register(ps *Pages, tt *tabtypes.Registry, act *actions.Service, sh *shell.Shell, project projectplugin.Project) (off func()) {
	offType := tt.Register(tabtypes.TabType{
		ID: ID, Kind: Kind, Priority: tabtypes.Builtin,
		CanOpen: func(address string) bool { _, ok := fsplugin.ParseAddress(address); return ok },
		Title:   ps.title,
		Icon:    icon.Folder.SVG(),
		Body:    ps.body,
		Status:  ps.status,
		Closed:  func(id int) { delete(ps.pages, id) },
	})
	offCmd := act.Add(actions.Command{ID: "folder:open", CLI: true, Run: func(ctx context.Context, a actions.Args) (string, error) {
		return ps.cliOpen(ctx, sh, project, a)
	}})
	return func() { offCmd(); offType() }
}

// within reports whether p is dir or under it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

func debugf(format string, a ...any) {
	if os.Getenv("ATTENTION_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", a...)
	}
}
