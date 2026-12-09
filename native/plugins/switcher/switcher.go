// Package switcher is the quick switcher (attention's QuickSwitcher core
// plugin, apps/web/builtin/QuickSwitcher.ts): a palette source over every
// file of the mounts, the recent files with no query, and its command.
package switcher

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arcships/rutis/go/rutis"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/fuzzy"
	"github.com/cunninghamcard-bit/attention/native/internal/natural"
	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	projectplugin "github.com/cunninghamcard-bit/attention/native/plugins/project"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

const (
	// ID is the plugin's name and its palette source's.
	ID = "switcher"

	// maxResults is SuggestModal's limit (apps/web/ui/suggest/SuggestModal.ts).
	maxResults = 100
)

// Plugin is the quick switcher while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "slots", "workspace", "project", "actions", "appearance"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh      *shell.Shell
			sl      *slots.Registry
			ws      Workspace
			project projectplugin.Project
			act     *actions.Service
			app     *appearance.Appearance
		)
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("slots", &sl); err != nil {
			return err
		}
		if err := rctx.Use("workspace", &ws); err != nil {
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
		ctx, cancel := context.WithCancel(context.Background())
		off := Register(New(ctx, ws, app, project.Files, sh.Update), sh, sl, act)
		rctx.Effect(func(context.Context) error {
			off()
			cancel()
			return nil
		})
		return nil
	},
})

// Workspace is the file opening and recent-file state the switcher uses.
type Workspace interface {
	Open(path string, nav *tabtypes.Nav, newTab bool)
	Display(path string) string
	RecentFiles() []string
}

type activeProjectProvider interface {
	ActiveProject() (projectplugin.Mount, bool)
}

type filesFn func(context.Context) (projectplugin.Listing, error)

// Switcher is the source's state, on the main thread only.
type Switcher struct {
	app   *appearance.Appearance
	ctx   context.Context
	ws    Workspace
	files filesFn
	post  func(func())

	listing    *projectplugin.Listing // the last walk
	busy       bool
	gen        int
	names      []string // titles: display paths, .md dropped
	paths      []string
	mountIDs   []string
	mountNames []string
}

// New is a switcher listing files with files and posting to the main
// thread with post.
func New(ctx context.Context, ws Workspace, app *appearance.Appearance, files filesFn, post func(func())) *Switcher {
	return &Switcher{app: app, ctx: ctx, ws: ws, files: files, post: post}
}

// SetListing uses a walk of the mounts (a test's, or one done elsewhere).
func (s *Switcher) SetListing(l projectplugin.Listing) {
	s.listing = &l
	s.useListing()
}

// Source is the switcher's palette source.
func (s *Switcher) Source() slots.PaletteSource {
	return slots.PaletteSource{
		ID: ID, Placeholder: "Search files…",
		Open:       s.refresh,
		Items:      s.items,
		Generation: func() int { return s.gen },
		Empty: func(query string) string {
			switch {
			case s.listing == nil:
				return "Listing files…"
			case strings.TrimSpace(query) == "":
				return "No recent files"
			}
			return "No matches"
		},
		Footer: func(_ string) {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s.listing != nil && s.listing.Truncated {
				ui.Text("Listing stopped at its limit; narrow the mounts for a complete list.").
					Style(style.TextColor(style.Palette.TextMuted), style.FontSize(11), style.Padding(4, 8))
			}
		},
	}
}

// refresh walks the mounts again on a goroutine; the last walk shows
// meanwhile.
func (s *Switcher) refresh() {
	if s.busy {
		return
	}
	s.busy = true
	go func() {
		listing, err := s.files(s.ctx)
		s.post(func() {
			s.busy = false
			if err == nil {
				s.SetListing(listing)
			}
		})
	}()
}

// useListing is QuickSwitcher.getItems: every file, sorted by path
// naturally, its text the path without ".md" (getQuickSwitcherFileTitle).
// The reader shows every file type (attention's showAllFileTypes).
func (s *Switcher) useListing() {
	type item struct{ title, path, mountID, mountName string }
	items := make([]item, 0, len(s.listing.Files))
	for _, f := range s.listing.Files {
		display := f.Path
		if s.ws != nil {
			display = s.ws.Display(f.Path)
		}
		mName := ""
		if k := strings.IndexByte(display, '/'); k > 0 {
			mName = display[:k]
		}
		items = append(items, item{title(display), f.Path, f.Mount, mName})
	}
	sort.SliceStable(items, func(i, j int) bool { return natural.Less(items[i].title, items[j].title) })
	s.names, s.paths = s.names[:0], s.paths[:0]
	s.mountIDs, s.mountNames = s.mountIDs[:0], s.mountNames[:0]
	for _, it := range items {
		s.names = append(s.names, it.title)
		s.paths = append(s.paths, it.path)
		s.mountIDs = append(s.mountIDs, it.mountID)
		s.mountNames = append(s.mountNames, it.mountName)
	}
	s.gen++
}

func (s *Switcher) item(i int) slots.PaletteItem {
	name, path := s.names[i], s.paths[i]
	base, dir := name, ""
	if k := strings.LastIndexByte(name, '/'); k >= 0 {
		base, dir = name[k+1:], name[:k]
	}
	var ic *ui.SVG
	if s.app != nil {
		ic = s.app.Icons().For(base)
	}
	return slots.PaletteItem{Key: "f:" + path, Label: base, Detail: dir, Hint: s.mountNames[i], Icon: ic,
		Choose: func(newTab bool) {
			if s.ws != nil {
				s.ws.Open(path, nil, newTab)
			}
		}}
}

// items returns recent files when empty, scoped project files for "@project",
// or clear Current Project then Other Projects buckets (RFC 0008 §6).
func (s *Switcher) items(query string) []slots.PaletteItem {
	q := strings.TrimSpace(query)
	var out []slots.PaletteItem
	if q == "" {
		if s.ws == nil {
			return nil
		}
		for _, path := range s.ws.RecentFiles() {
			for i, candidate := range s.paths {
				if candidate == path {
					out = append(out, s.item(i))
					break
				}
			}
		}
		return out
	}
	if scope, rest, ok := parseProjectScope(q); ok {
		indices := s.scopedIndices(scope)
		return s.rankIndices(rest, indices, maxResults)
	}
	if activeID := s.activeMountID(); activeID != "" {
		var curIdx, otherIdx []int
		for i, id := range s.mountIDs {
			if id == activeID {
				curIdx = append(curIdx, i)
			} else {
				otherIdx = append(otherIdx, i)
			}
		}
		cur := s.rankIndices(q, curIdx, 6)
		other := s.rankIndices(q, otherIdx, maxResults-len(cur))
		return append(cur, other...)
	}
	for _, r := range fuzzy.Rank(q, len(s.names), func(i int) string { return s.names[i] }, maxResults) {
		out = append(out, s.item(r.Index))
	}
	return out
}

func (s *Switcher) activeMountID() string {
	if p, ok := s.ws.(activeProjectProvider); ok {
		if m, has := p.ActiveProject(); has {
			return m.ID
		}
	}
	return ""
}

func (s *Switcher) scopedIndices(scope string) []int {
	if scope == "" {
		out := make([]int, len(s.names))
		for i := range s.names {
			out[i] = i
		}
		return out
	}
	lower := strings.ToLower(scope)
	var exact, prefix []int
	for i, name := range s.mountNames {
		ln := strings.ToLower(name)
		switch {
		case ln == lower:
			exact = append(exact, i)
		case strings.HasPrefix(ln, lower):
			prefix = append(prefix, i)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return prefix
}

func (s *Switcher) rankIndices(q string, indices []int, limit int) []slots.PaletteItem {
	if len(indices) == 0 || limit <= 0 {
		return nil
	}
	if q == "" {
		n := min(len(indices), limit)
		out := make([]slots.PaletteItem, n)
		for i := range n {
			out[i] = s.item(indices[i])
		}
		return out
	}
	ranks := fuzzy.Rank(q, len(indices), func(i int) string { return s.names[indices[i]] }, limit)
	out := make([]slots.PaletteItem, len(ranks))
	for i, r := range ranks {
		out[i] = s.item(indices[r.Index])
	}
	return out
}

// Register adds the source and its command until off is called.
func Register(s *Switcher, sh *shell.Shell, sl *slots.Registry, act *actions.Service) (off func()) {
	open := func() { sl.OpenPalette(ID) }
	offs := []func(){
		sl.RegisterPaletteSource(s.Source()),
		act.Add(actions.Command{ID: "switcher:open", Title: "Open quick switcher", Keys: "Ctrl O", Main: open,
			Run: func(ctx context.Context, _ actions.Args) (string, error) {
				return shell.OnMain(ctx, sh, func() (string, error) { open(); return "", nil })
			}}),
	}
	return func() {
		for _, off := range offs {
			off()
		}
	}
}

// title is getQuickSwitcherFileTitle: a Markdown file without its
// extension.
func title(display string) string {
	if strings.EqualFold(filepath.Ext(display), ".md") {
		return display[:len(display)-3]
	}
	return display
}

func parseProjectScope(q string) (scope, rest string, ok bool) {
	if !strings.HasPrefix(q, "@") {
		return "", "", false
	}
	body := q[1:]
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		return body[:i], strings.TrimSpace(body[i+1:]), true
	}
	return body, "", true
}
