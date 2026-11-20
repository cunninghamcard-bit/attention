// Package outline is the outline UI plugin: the right dock's Outline
// panel, showing Markdown headings from the index (or reading-view tocprogress)
// and lightweight code symbols (Go, Rust, Python, TS/JS) for code files.
package outline

import (
	"context"
	"fmt"
	"strconv"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/emptystate"
	"github.com/cunninghamcard-bit/acard-ui/components/skeleton"
	"github.com/cunninghamcard-bit/acard-ui/components/tocprogress"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	indexplugin "github.com/cunninghamcard-bit/attention/native/plugins/index"
	"github.com/cunninghamcard-bit/attention/native/plugins/layout"
	"github.com/cunninghamcard-bit/attention/native/plugins/markdownui"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
	"github.com/cunninghamcard-bit/attention/native/plugins/workspace"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

// ID is the plugin's name; PanelID the slot id (OutlineView.getViewType).
const (
	ID      = "outline-ui"
	PanelID = "outline"
)

// Plugin registers the Outline panel while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:     ID,
	Inject:   []string{"shell", "slots", "layout", "workspace", "fs", "index", "actions"},
	Optional: []string{markdownui.Service},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh  *shell.Shell
			sl  *slots.Registry
			lyt *layout.Layout
			ws  *workspace.Workspace
			fs  fsplugin.FS
			idx indexplugin.Index
			act *actions.Service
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
		if err := rctx.Use("index", &idx); err != nil {
			return err
		}
		if err := rctx.Use("actions", &act); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		p := &Pane{ctx: ctx, post: sh.Update, ws: ws, fs: fs, idx: idx, reading: func(id int) (markdownui.Reading, bool) {
			var v *markdownui.Viewer
			if ok, _ := rctx.Get(markdownui.Service, &v); !ok || v == nil {
				return markdownui.Reading{}, false
			}
			return v.Reading(id)
		}}
		off := sl.RegisterPanel(slots.Panel{
			ID: PanelID, Title: "Outline", Icon: icon.List.SVG(), Dock: slots.Context, Order: 1,
			View: p.view,
		})
		rctx.On(indexplugin.ChangedEvent, func(context.Context, ...any) (any, error) {
			sh.Update(p.fetch)
			return nil, nil
		})
		reveal := func() { lyt.RevealPanel(PanelID) }
		offCmd := act.Add(actions.Command{ID: "outline:open", Title: "Open outline", Main: reveal, Run: func(ctx context.Context, _ actions.Args) (string, error) {
			return shell.OnMain(ctx, sh, func() (string, error) { reveal(); return "", nil })
		}})
		rctx.Effect(func(context.Context) error {
			offCmd()
			off()
			cancel()
			return nil
		})
		return nil
	},
})

type tabs interface {
	ActiveTab() (tabtypes.Info, bool)
	Open(path string, nav *tabtypes.Nav, newTab bool)
}

type tocKey struct{ version, headings, words int }

// Pane is the panel's state, on the main thread only.
type Pane struct {
	ctx  context.Context
	post func(func())
	ws   tabs
	fs   fsplugin.FS
	idx  indexplugin.Index
	// reading is tab id's markdown reading view, false for none.
	reading func(id int) (markdownui.Reading, bool)
	// borders draws the table of contents' track.
	borders appearance.Borders

	tab        int    // the active tab last seen
	want       string // the active path last seen
	path       string // the path the headings are for
	version    int
	fetchedVer int
	seq        int
	cancel     context.CancelFunc
	loading    bool
	err        string
	headings   []indexplugin.Heading
}

// sync starts a fetch when the active path moved (or when a code file's
// Version bumped after an edit). Called from View.
func (p *Pane) sync() {
	path := ""
	p.tab, p.version = 0, 0
	if p.ws != nil {
		if info, ok := p.ws.ActiveTab(); ok {
			path, p.tab, p.version = info.Path, info.ID, info.Version
		}
	}
	if path == p.want && (!isCodeFile(path) || p.version == p.fetchedVer) {
		return
	}
	p.want = path
	p.fetchedVer = p.version
	p.fetch()
}

// fetch is Search.start: a newer seq drops a stale result. An empty path
// clears at once; the index/fs are never called from View.
func (p *Pane) fetch() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.seq++
	seq := p.seq
	p.headings, p.err, p.loading, p.path = nil, "", false, p.want
	path := p.want
	if path == "" || p.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.cancel = cancel
	p.loading = true
	go func() {
		var (
			hs  []indexplugin.Heading
			err error
		)
		if isCodeFile(path) && p.fs.Read != nil {
			var f fsplugin.File
			f, err = p.fs.Read(ctx, path, codeMaxBytes)
			if err == nil && !f.Binary && !f.TooLarge {
				hs = extractCodeSymbols(path, f.Text)
			}
		} else if p.idx.Headings != nil {
			hs, err = p.idx.Headings(ctx, path)
		}
		p.post(func() {
			if seq != p.seq {
				return
			}
			p.loading, p.cancel = false, nil
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					p.err = err.Error()
				}
				return
			}
			p.headings = hs
		})
	}()
}

func (p *Pane) view(c *ui.Context, _ slots.PanelProps) {
	p.sync()
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		if p.want == "" {
			ui.Box(c).Padding(20, 12).Children(func() {
				emptystate.EmptyState(c.Key("outline:none"), emptystate.EmptyStateProps{
					Title:       "No active file",
					Description: "Open a document or source file to view its outline.",
					IconKey:     "list",
					Icon:        func() ui.Element { return ui.Icon(c, icon.List.SVG()).Size(20, 20) },
				})
			})
			return
		}
		if p.reading != nil {
			if r, ok := p.reading(p.tab); ok {
				p.toc(c, r)
				return
			}
		}
		if p.err != "" {
			ui.Text(c, p.err).FontSize(12).TextColor(t.Danger).Padding(4, 12)
			return
		}
		if p.loading {
			ui.Box(c).Padding(10, 12).Children(func() {
				skeleton.Skeleton(c, skeleton.SkeletonProps{Label: "Loading the outline", Lines: 4})
			})
			return
		}
		if len(p.headings) == 0 {
			title := "No headings found"
			if isCodeFile(p.path) {
				title = "No symbols found"
			}
			ui.Box(c).Padding(20, 12).Children(func() {
				emptystate.EmptyState(c.Key("outline:empty"), emptystate.EmptyStateProps{
					Title:       title,
					Description: "Functions, types, and headings appear here.",
					IconKey:     "list-empty",
					Icon:        func() ui.Element { return ui.Icon(c, icon.List.SVG()).Size(20, 20) },
				})
			})
			return
		}
		hs := p.headings
		path := p.path
		ui.List(c, nil, len(hs), func(i int) {
			h := hs[i]
			item := aui.SideRow(c, aui.SideRowProps{Key: fmt.Sprintf("h:%d:%d", h.Line, i), Depth: max(h.Level-1, 0)})
			if item.Clicked() {
				if p.ws != nil {
					// Heading.Line is 0-based; Nav is 1-based (tabtypes.Nav).
					p.ws.Open(path, &workspace.Nav{Line: h.Line + 1}, false)
				}
			}
			item.Children(func() {
				ui.Text(c, h.Heading).FontSize(13).SingleLine().Ellipsis("…").Shrink(1)
			})
		}).Grow(1).FillWidth().PaddingY(4)
	})
}

// toc is the reading view's outline: ACard's tocprogress, keyed by the tab.
// Levels count from the shallowest heading, deeper ones sharing the third.
// tocprogress draws from the frame before and asks for none, so a view new
// to it gets one more frame. Per frame it makes an item per heading.
func (p *Pane) toc(c *ui.Context, r markdownui.Reading) {
	if len(r.Headings) == 0 {
		ui.Text(c, "No headings found").TextColor(c.Theme().TextMuted).Padding(12)
		return
	}
	top := r.Headings[0].Level
	for _, h := range r.Headings {
		top = min(top, h.Level)
	}
	items := make([]tocprogress.TocProgressItem, len(r.Headings))
	for i, h := range r.Headings {
		items[i] = tocprogress.TocProgressItem{ID: strconv.Itoa(i), Label: h.Text, Level: min(3, h.Level-top+1), Ref: h.Ref}
	}
	ui.Scroll(c).Grow(1).Fill().Children(func() {
		col := ui.Column(c).Key(p.tab).FillWidth().Padding(4)
		shown := ui.Local(col, "shown", func() tocKey { return tocKey{} })
		if k := (tocKey{p.version, len(r.Headings), r.Words}); k != *shown {
			*shown = k
			c.AnimationFrame()
		}
		col.Children(func() {
			p.borders.View(c, func() {
				// The panel's header names it.
				tocprogress.TocProgress(c, nil, tocprogress.TocProgressProps{Items: items, Scroll: r.Scroll, Title: new(""), WordCount: r.Words})
			})
		})
	})
}
