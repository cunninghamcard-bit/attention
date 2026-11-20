// Package backlinks is the backlinks UI plugin: the right dock's
// Backlinks panel, a port of attention's BacklinksView
// (apps/web/builtin/BacklinksView.ts) over the index service's linked
// mentions.
//
// On a web page's tab it lists the notes and pages citing its URL
// (index.Index URLBacklinks), the reader's own.
//
// Left out: Unlinked mentions (the TS view renders that section empty).
package backlinks

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/emptystate"
	"github.com/cunninghamcard-bit/acard-ui/components/hovercard"
	"github.com/cunninghamcard-bit/acard-ui/components/popover"
	"github.com/cunninghamcard-bit/acard-ui/components/skeleton"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	indexplugin "github.com/cunninghamcard-bit/attention/native/plugins/index"
	"github.com/cunninghamcard-bit/attention/native/plugins/layout"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
	"github.com/cunninghamcard-bit/attention/native/plugins/workspace"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

const (
	// ID is the plugin's name; PanelID the slot id (BacklinksView.getViewType).
	ID      = "backlinks-ui"
	PanelID = "backlink"

	// webKind is the web viewer's tab kind.
	webKind = "webviewer"

	previewReadBytes = 4096
	previewMaxLines  = 10
	previewMaxChars  = 480

	// mentionWindow is how many runes of a mention's line the row shows:
	// the match and the text around it, inside the panel's measure at 12
	// points of the mono stack.
	mentionWindow = 28
	// previewCardWidth is the hovercard's measure, in DIPs: wider than the
	// panel's 12rem minimum, short of its 22rem maximum, so a note's lines
	// wrap at a readable length rather than one word a line.
	previewCardWidth = 260
)

// Plugin registers the Backlinks panel while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "slots", "layout", "workspace", "index", "actions", "appearance", "fs"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh  *shell.Shell
			sl  *slots.Registry
			lyt *layout.Layout
			ws  *workspace.Workspace
			idx indexplugin.Index
			act *actions.Service
			app *appearance.Appearance
			fs  fsplugin.FS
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
		if err := rctx.Use("index", &idx); err != nil {
			return err
		}
		if err := rctx.Use("actions", &act); err != nil {
			return err
		}
		if err := rctx.Use("appearance", &app); err != nil {
			return err
		}
		if err := rctx.Use("fs", &fs); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		p := &Pane{
			app: app, ctx: ctx, post: sh.Update, ws: ws, idx: idx, fs: fs,
			collapsed: map[string]bool{}, previews: map[string]previewEntry{},
		}
		off := sl.RegisterPanel(slots.Panel{
			ID: PanelID, Title: "Backlinks", Icon: icon.Link.SVG(), Dock: slots.Context, Order: 2,
			View: p.view, State: p.state, Restore: p.restore,
		})
		rctx.On(indexplugin.ChangedEvent, func(context.Context, ...any) (any, error) {
			sh.Update(p.fetch)
			return nil, nil
		})
		reveal := func() { lyt.RevealPanel(PanelID) }
		offCmd := act.Add(actions.Command{ID: "backlink:open", Title: "Open backlinks", Main: reveal, Run: func(ctx context.Context, _ actions.Args) (string, error) {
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
	OpenResource(address string, o workspace.OpenOptions) error
}

// Pane is the panel's state, on the main thread only.
type Pane struct {
	app  *appearance.Appearance
	ctx  context.Context
	post func(func())
	ws   tabs
	idx  indexplugin.Index
	fs   fsplugin.FS
	// borders draws the empty state's frame.
	borders appearance.Borders

	want      string // the active path, or web page's URL, last seen
	web       bool   // want is a URL
	seq       int
	cancel    context.CancelFunc
	loading   bool
	err       string
	results   []indexplugin.Backlink
	collapsed map[string]bool // per source note
	previews  map[string]previewEntry
	rows      []row
	dirty     bool
}

func (p *Pane) state() json.RawMessage {
	var collapsed []string
	for path, on := range p.collapsed {
		if on {
			collapsed = append(collapsed, path)
		}
	}
	slices.Sort(collapsed)
	data, _ := json.Marshal(savedState{Collapsed: collapsed})
	return data
}

func (p *Pane) restore(data json.RawMessage) {
	var st savedState
	if json.Unmarshal(data, &st) != nil {
		return
	}
	p.collapsed = map[string]bool{}
	for _, path := range st.Collapsed {
		if path != "" {
			p.collapsed[path] = true
		}
	}
}

// sync starts a fetch when the active path moved. Called from View.
func (p *Pane) sync() {
	path, web := "", false
	if p.ws != nil {
		if info, ok := p.ws.ActiveTab(); ok {
			path = info.Path
			if path == "" && info.Kind == webKind {
				path, web = info.Address, true
			}
		}
	}
	if path == p.want {
		return
	}
	p.want, p.web = path, web
	p.fetch()
}

// fetch is Search.start: a newer seq drops a stale result. An empty path
// clears at once; the index is never called from View.
func (p *Pane) fetch() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.seq++
	seq := p.seq
	p.results, p.err, p.loading, p.dirty = nil, "", false, true
	path, web := p.want, p.web
	if path == "" || p.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.cancel = cancel
	p.loading = true
	go func() {
		backlinks := p.idx.Backlinks
		if web {
			backlinks = p.idx.URLBacklinks
		}
		res, err := backlinks(ctx, path)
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
			p.results = res
			p.dirty = true
		})
	}()
}

func (p *Pane) flatten() []row {
	if !p.dirty {
		return p.rows
	}
	p.rows = p.rows[:0]
	for i := range p.results {
		b := &p.results[i]
		p.rows = append(p.rows, row{src: b, mention: -1})
		if p.collapsed[b.Path+b.URL] {
			continue
		}
		for m := range b.Mentions {
			p.rows = append(p.rows, row{src: b, mention: m})
		}
	}
	p.dirty = false
	return p.rows
}

func (p *Pane) mentionCount() int {
	n := 0
	for _, b := range p.results {
		n += len(b.Mentions)
	}
	return n
}

func (p *Pane) view(c *ui.Context, _ slots.PanelProps) {
	p.sync()
	t := c.Theme()
	ui.Column(c).Fill().Children(func() {
		if p.want == "" {
			ui.Text(c, "No active file").TextColor(t.TextMuted).Padding(12)
			return
		}
		if p.err != "" {
			ui.Text(c, p.err).FontSize(12).TextColor(t.Danger).Padding(4, 12)
			return
		}
		if p.loading {
			ui.Box(c).Padding(10, 12).Children(func() {
				skeleton.Skeleton(c, skeleton.SkeletonProps{Label: "Loading the backlinks", Lines: 4})
			})
			return
		}
		if len(p.results) == 0 {
			p.borders.View(c, func() {
				emptystate.EmptyState(c, emptystate.EmptyStateProps{
					Title: "No backlinks", Description: "Notes that link to this one show up here.", Label: "No backlinks",
					Icon: func() ui.Element { return ui.Icon(c, icon.Link.Stroke(1.75)).Size(20, 20) }, IconKey: "link",
				})
			})
			return
		}
		n := p.mentionCount()
		ui.Text(c, fmt.Sprintf("Linked mentions %d", n)).FontSize(12).TextColor(t.TextMuted).Padding(4, 12)
		rows := p.flatten()
		ui.List(c, nil, len(rows), func(i int) {
			r := rows[i]
			b := r.src
			if r.mention < 0 {
				p.fileRow(c, b)
				return
			}
			m := &b.Mentions[r.mention]
			item := aui.SideRow(c, aui.SideRowProps{Key: fmt.Sprintf("m:%s%s:%d", b.Path, b.URL, r.mention), Depth: 2})
			if item.Clicked() {
				p.open(b, m)
			}
			item.Children(func() {
				highlighted(c, m)
			})
		}).Grow(1).FillWidth().PaddingY(4)
	})
}

func (p *Pane) fileRow(c *ui.Context, b *indexplugin.Backlink) {
	t := c.Theme()
	item := aui.SideRow(c, aui.SideRowProps{Key: "f:" + b.Path + b.URL, Depth: 0})
	if item.Clicked() {
		var first *indexplugin.Mention
		if len(b.Mentions) > 0 {
			first = &b.Mentions[0]
		}
		p.open(b, first)
	}
	bCopy := b
	hovercard.HoverCard(c, item, hovercard.HoverCardProps{
		Side:  popover.PopoverBottom,
		Align: popover.PopoverEnd,
		Content: func() {
			p.previewCard(c, bCopy)
		},
	})
	item.Children(func() {
		if len(b.Mentions) > 0 {
			if aui.Disclosure(c, !p.collapsed[b.Path+b.URL], 14).Clicked() {
				p.collapsed[b.Path+b.URL] = !p.collapsed[b.Path+b.URL]
				p.dirty = true
			}
		} else {
			ui.Box(c).Width(14).Shrink(0)
		}
		if b.URL != "" {
			ui.Icon(c, icon.Globe.SVG()).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
		} else {
			p.app.Icons().Render(c, b.Display, false, false, t.Dark, 15)
		}
		ui.Text(c, b.Display).FontSize(13).SingleLine().Ellipsis("…").Shrink(1)
		if len(b.Mentions) > 0 {
			ui.Text(c, strconv.Itoa(len(b.Mentions))).FontSize(11).TextColor(t.TextMuted).Shrink(0)
		}
	})
}

// open shows a backlink's source: a note at the mention, a web page in a
// web tab.
func (p *Pane) open(b *indexplugin.Backlink, m *indexplugin.Mention) {
	if p.ws == nil {
		return
	}
	if b.URL != "" {
		_ = p.ws.OpenResource(b.URL, workspace.OpenOptions{Kind: webKind})
		return
	}
	path := b.Path
	var nav *workspace.Nav
	if m != nil {
		// Mention.Line/Col are 0-based; Nav is 1-based (tabtypes.Nav).
		nav = &workspace.Nav{Line: m.Line + 1, Col: m.Col + 1, Len: m.Len}
	}
	p.ws.Open(path, nav, false)
}

// previewCard renders a hovercard PagePreview for a backlinked note or URL.
func (p *Pane) previewCard(c *ui.Context, b *indexplugin.Backlink) {
	t := c.Theme()
	ui.Column(c).Width(previewCardWidth).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			if b.URL != "" {
				ui.Icon(c, icon.Globe.SVG()).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
			} else {
				p.app.Icons().Render(c, b.Display, false, false, t.Dark, 15)
			}
			ui.Text(c, b.Display).FontSize(13).FontWeight(600).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if len(b.Mentions) > 0 {
				ui.Text(c, fmt.Sprintf("%d", len(b.Mentions))).FontSize(11).TextColor(t.TextMuted).Shrink(0)
			}
		})
		if b.URL != "" {
			ui.Text(c, b.URL).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			return
		}
		entry := p.ensurePreview(b.Path)
		switch {
		case entry.loading:
			ui.Box(c).Padding(4, 0).Children(func() {
				skeleton.Skeleton(c, skeleton.SkeletonProps{Label: "Loading the preview", Lines: 2})
			})
		case entry.err != "":
			ui.Text(c, entry.err).FontSize(12).TextColor(t.Danger)
		case entry.snippet == "":
			ui.Text(c, "Empty file").FontSize(12).TextColor(t.TextMuted)
		default:
			// The preview is the card's content, not its furniture: the
			// primary foreground on its own leading, so a note's first lines
			// are read rather than skipped over as a caption.
			ui.Text(c, entry.snippet).FontSize(12).TextColor(t.Text).LineHeight(1.55)
		}
	})
}

func (p *Pane) ensurePreview(path string) previewEntry {
	if path == "" || p.fs.Read == nil {
		return previewEntry{}
	}
	if p.previews == nil {
		p.previews = map[string]previewEntry{}
	}
	if e, ok := p.previews[path]; ok {
		return e
	}
	entry := previewEntry{loading: true}
	p.previews[path] = entry
	go func() {
		f, err := p.fs.Read(p.ctx, path, previewReadBytes)
		p.post(func() {
			if err != nil {
				p.previews[path] = previewEntry{err: err.Error()}
				return
			}
			if f.Binary {
				p.previews[path] = previewEntry{snippet: "(binary file)"}
				return
			}
			p.previews[path] = previewEntry{snippet: formatPreviewSnippet(f.Text, previewMaxLines, previewMaxChars)}
		})
	}()
	return entry
}

// row is a source title or one of its mentions.
type row struct {
	src     *indexplugin.Backlink
	mention int // -1 on the source's title
}

// previewEntry caches a lazy-loaded file snippet for hovercard previews.
type previewEntry struct {
	loading bool
	snippet string
	err     string
}

// savedState is which source files the user collapsed.
type savedState struct {
	Collapsed []string `json:"collapsed"`
}

func formatPreviewSnippet(text string, maxLines, maxChars int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	truncated := false
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	out := strings.Join(lines, "\n")
	runes := []rune(out)
	if maxChars > 0 && len(runes) > maxChars {
		out = strings.TrimSpace(string(runes[:maxChars]))
		truncated = true
	}
	if truncated {
		return out + "…"
	}
	return out
}

// highlighted is a mention as "line: text" with the link marked
// (BacklinksView.appendHighlightedText). Col is 0-based bytes in Text.
//
// TS shows the line from its first character, which puts a match far into
// a long line past the row's edge; here the row shows a window centred on
// the match, marked with an ellipsis at whichever end was cut, so the
// link is in view and the text balancing it is on both sides.
func highlighted(c *ui.Context, m *indexplugin.Mention) {
	t := c.Theme()
	text := m.Text
	from := min(max(0, m.Col), len(text))
	to := min(from+max(0, m.Len), len(text))
	start, end := mentionWindowOf(text, from, to, mentionWindow)
	// A match longer than the window is shown as much of itself as fits,
	// so every slice below stays inside the window.
	from, to = max(from, start), min(to, end)

	spans := []ui.Span{{Text: strconv.Itoa(m.Line+1) + ": ", Color: t.TextMuted}}
	if start > 0 {
		spans = append(spans, ui.Span{Text: "…"})
	}
	if from > start {
		spans = append(spans, ui.Span{Text: text[start:from]})
	}
	spans = append(spans, ui.Span{Text: text[from:to], Background: t.Selection})
	if to < end {
		spans = append(spans, ui.Span{Text: text[to:end]})
	}
	if end < len(text) {
		spans = append(spans, ui.Span{Text: "…"})
	}
	ui.RichText(c, spans...).FontSize(12).Font(appearance.MonoFont).SingleLine().Ellipsis("…").Shrink(1)
}

// mentionWindowOf is the byte range of text that highlighted shows: width
// runes centred on [from, to), moved along to hold the whole match when the
// match is narrower than the window, and pinned to the line's ends where
// the match sits near one. A match wider than the window starts the window.
func mentionWindowOf(text string, from, to, width int) (start, end int) {
	total := utf8.RuneCountInString(text)
	if width <= 0 || total <= width {
		return 0, len(text)
	}
	// The match's place in runes, from its bytes: Col counts bytes and a
	// window counts runes, and a byte offset between them splits a
	// character.
	lo := utf8.RuneCountInString(text[:from])
	hi := lo + utf8.RuneCountInString(text[from:to])
	if hi-lo >= width {
		start, end = lo, lo+width
	} else {
		start = (lo + hi - width) / 2
		if start < 0 {
			start = 0
		}
		if end = start + width; end > total {
			start, end = total-width, total
		}
	}
	return runeOffset(text, start), runeOffset(text, end)
}

// runeOffset is the byte offset of the n-th rune of text, and the line's
// length past its last.
func runeOffset(text string, n int) int {
	count := 0
	for i := range text {
		if count == n {
			return i
		}
		count++
	}
	return len(text)
}
