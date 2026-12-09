// Package layout is the layout UI plugin (dsh's ui-layout).
package layout

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/tooltip"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/paths"
	"github.com/cunninghamcard-bit/attention/native/internal/persist"
	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
	auiicon "github.com/cunninghamcard-bit/attention/native/ui/icon"
)

const (
	// ID is the plugin's name.
	ID = "layout"
	// headerHeight is the band above the cards: window controls, the
	// toggles and the nav buttons.
	headerHeight = 30
	toggleSize   = 24
	// statusHeight is the center pane's footer: the active tab's status
	// items under the editor's card.
	statusHeight = 26
)

var (
	// Plugin arranges the window while loaded.
	Plugin = rutis.Define(rutis.Plugin[struct{}]{
		Name:   ID,
		Inject: []string{"shell", "slots", "actions", "appearance"},
		Apply: func(rctx *rutis.Ctx, _ struct{}) error {
			var sh *shell.Shell
			var sl *slots.Registry
			var act *actions.Service
			var app *appearance.Appearance
			if err := rctx.Use("shell", &sh); err != nil {
				return err
			}
			if err := rctx.Use("slots", &sl); err != nil {
				return err
			}
			if err := rctx.Use("actions", &act); err != nil {
				return err
			}
			if err := rctx.Use("appearance", &app); err != nil {
				return err
			}
			l := New(sh, sl, app)
			saver := persist.New(sh, paths.LayoutPath(), func() any { return l.Snapshot() })
			l.SaveSoon = saver.Soon
			if s, ok := load(); ok {
				sh.Update(func() { l.Restore(s) })
			}
			rctx.On(fsplugin.WatchErrorEvent, func(_ context.Context, args ...any) (any, error) {
				if len(args) > 0 {
					msg := fmt.Sprint(args[0])
					sh.Update(func() { l.notice = msg })
				}
				return nil, nil
			})
			off := Register(l, sh, sl, act)
			rctx.Provide("layout", l)
			rctx.Effect(func(ctx context.Context) error {
				off()
				saver.Final(ctx)
				return nil
			})
			return nil
		},
	})
)

type state struct {
	PanelOpen   bool                       `json:"panelOpen"`
	LeftWidth   float32                    `json:"leftWidth"`
	LeftPanel   string                     `json:"leftPanel,omitempty"`
	RightOpen   bool                       `json:"rightOpen"`
	RightWidth  float32                    `json:"rightWidth,omitempty"`
	Collapsed   []string                   `json:"collapsed,omitempty"`
	PanelStates map[string]json.RawMessage `json:"panelStates,omitempty"`
}

// Layout is the window's arrangement (RFC 0003 §3): the sidebar, the
// content card, and the context column.
type Layout struct {
	sh                    *shell.Shell
	slots                 *slots.Registry
	app                   *appearance.Appearance
	act                   *actions.Service
	leftOpen, rightOpen   bool
	leftWidth, rightWidth float32
	leftPanel             string
	collapsed             map[string]bool
	reveals               map[string]int
	saved                 map[string]json.RawMessage
	restored              map[string]bool
	seenLeft              float32
	notice                string

	SaveSoon func()
}

// New is the first run's layout: the sidebar open, the context column
// closed.
func New(sh *shell.Shell, sl *slots.Registry, app *appearance.Appearance) *Layout {
	return &Layout{
		sh: sh, slots: sl, app: app,
		leftOpen: true, rightOpen: false, leftWidth: 248, rightWidth: 280,
		collapsed: map[string]bool{}, reveals: map[string]int{}, restored: map[string]bool{},
	}
}

// Restore applies a saved state.
func (l *Layout) Restore(s state) {
	if s.LeftWidth >= 120 {
		l.leftWidth = s.LeftWidth
	}
	if s.RightWidth >= 120 {
		l.rightWidth = s.RightWidth
	}
	l.leftOpen, l.rightOpen, l.leftPanel = s.PanelOpen, s.RightOpen, s.LeftPanel
	l.collapsed = map[string]bool{}
	for _, id := range s.Collapsed {
		l.collapsed[id] = true
	}
	l.saved, l.restored = s.PanelStates, map[string]bool{}
}

// Snapshot is the state to save.
func (l *Layout) Snapshot() state {
	s := state{PanelOpen: l.leftOpen, LeftWidth: l.leftWidth, LeftPanel: l.leftPanel,
		RightOpen: l.rightOpen, RightWidth: l.rightWidth}
	for id, shut := range l.collapsed {
		if shut {
			s.Collapsed = append(s.Collapsed, id)
		}
	}
	slices.Sort(s.Collapsed)
	out := maps.Clone(l.saved)
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	keep := func(id string, st func() json.RawMessage) {
		if st != nil && l.restored[id] {
			out[id] = st()
		}
	}
	for _, d := range []slots.Dock{slots.Sidebar, slots.Context} {
		for _, p := range l.slots.Panels(d) {
			keep(p.ID, p.State)
		}
	}
	for _, o := range l.slots.Overlays() {
		keep(o.ID, o.State)
	}
	for _, src := range l.slots.PaletteSources() {
		keep(src.ID, src.State)
	}
	if len(out) > 0 {
		s.PanelStates = out
	}
	return s
}

// Open reports whether the sidebar or the context column is open.
func (l *Layout) Open(d slots.Dock) bool {
	if l == nil {
		return false
	}
	if d == slots.Context {
		return l.rightOpen
	}
	return l.leftOpen
}

// Toggle opens or closes the sidebar or the context column.
func (l *Layout) Toggle(d slots.Dock) {
	if l == nil {
		return
	}
	if d == slots.Context {
		l.rightOpen = !l.rightOpen
	} else {
		l.leftOpen = !l.leftOpen
	}
	l.changed()
}

// RevealPanel shows the panel: a sidebar panel becomes the shown one, a
// context section expands; either way its side opens.
func (l *Layout) RevealPanel(id string) {
	if l == nil {
		return
	}
	for _, d := range []slots.Dock{slots.Sidebar, slots.Context} {
		for _, p := range l.slots.Panels(d) {
			if p.ID != id {
				continue
			}
			if d == slots.Sidebar {
				l.leftOpen, l.leftPanel = true, id
			} else {
				l.rightOpen = true
				delete(l.collapsed, id)
			}
			l.reveals[id]++
			l.changed()
			return
		}
	}
}

// ShownPanel is the ID of the sidebar's shown panel, "" for none; the
// context column shows all of its panels.
func (l *Layout) ShownPanel(d slots.Dock) string {
	if l == nil || d != slots.Sidebar {
		return ""
	}
	if p := shownPanel(l.slots.Panels(d), l.leftPanel); p != nil {
		return p.ID
	}
	return ""
}

// LeftHeaderSpace is the room a header at the window's top-left leaves
// for the window controls.
func (l *Layout) LeftHeaderSpace() float32 {
	c := ui.Current()
	if left := c.TitleBar().Get().Left; left > 0 {
		return max(left, 80)
	}
	return 0
}

// ToggleButton draws the sidebar's or the context column's toggle.
func (l *Layout) ToggleButton(d slots.Dock) ui.Element {
	glyph := auiicon.Must("panel-left")
	if d == slots.Context {
		glyph = auiicon.Must("panel-right")
	}
	tip := "Expand"
	if l.Open(d) {
		tip = "Collapse"
	}
	b := button.Button(button.ButtonProps{
		Label: tip, Variant: button.ButtonGhost, Size: button.ButtonSm, Height: 24,
		Children: func() { ui.Icon(glyph).Style(style.Width(14), style.Height(14)) },
	}).Style(style.Width(24), style.PaddingX(0)).OnClick(func() {
		l.Toggle(d)
	})
	tooltip.Tooltip(b, tooltip.TooltipProps{Text: tip})
	return b
}

// View is the window's root.
func (l *Layout) View() {
	c := ui.Current()
	base := l.app.UI()
	c.SetTheme(base)
	overlays := l.slots.Overlays()
	for _, o := range overlays {
		if o.Order < 0 {
			l.restore(o.ID, o.Restore)
			o.View()
		}
	}
	// TODO(mygo 1.0): .Background(aui.TokensFor(base).BgWindow) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch), style.Background(aui.TokensFor(base).BgWindow)).Children(func() {
		if l.leftOpen {
			l.sidebar()
		}
		l.card()
		if l.rightOpen {
			l.context()
		}
		l.toggles()
	})
	for _, src := range l.slots.PaletteSources() {
		l.restore(src.ID, src.Restore)
	}
	for _, o := range overlays {
		if o.Order >= 0 {
			l.restore(o.ID, o.Restore)
			o.View()
		}
	}
	if l.leftWidth != l.seenLeft {
		l.seenLeft = l.leftWidth
		l.changed()
	}
}

// toggles are the two toggles at the window's top corners, where they
// stay whether their column is open or not, so a click never moves them.
func (l *Layout) toggles() {
	top := float32(headerHeight-toggleSize) / 2
	// TODO(mygo 1.0): .Left(l.toggleLeft()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	l.ToggleButton(slots.Sidebar).Style(style.Position(style.Absolute), style.Top(top), style.Left(l.toggleLeft()))
	// TODO(mygo 1.0): .Right(l.toggleRight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Right(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	l.ToggleButton(slots.Context).Style(style.Position(style.Absolute), style.Top(top), style.Right(l.toggleRight()))
}

// toggleLeft is the sidebar toggle's left edge: past the window controls.
func (l *Layout) toggleLeft() float32 {
	c := ui.Current()
	return max(l.LeftHeaderSpace(), c.Theme().Spacing)
}

// toggleRight is the context toggle's right edge: inside the window
// controls on the right, where a system has them.
func (l *Layout) toggleRight() float32 {
	c := ui.Current()
	return c.Theme().Spacing + c.TitleBar().Get().Right
}

func (l *Layout) changed() {
	if l.SaveSoon != nil {
		l.SaveSoon()
	}
}

func (l *Layout) restore(id string, fn func(json.RawMessage)) {
	if l.restored[id] {
		return
	}
	l.restored[id] = true
	if st, ok := l.saved[id]; ok {
		delete(l.saved, id)
		if fn != nil {
			fn(st)
		}
	}
}

// card is the content area, inset from the window's tint: the center
// draws its cards in it (aui.Card), below a band level with the columns'
// headers that holds the nav buttons while the sidebar is closed.
func (l *Layout) card() {
	c := ui.Current()
	t := c.Theme()
	gap := t.Spacing
	left, right := gap, gap
	if l.leftOpen {
		left = gap / 2
	}
	if l.rightOpen {
		right = gap / 2
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		band := ui.Row().Style(style.Height(headerHeight), style.NoShrink(true), style.Width(style.Fill), style.Gap(2), style.Align(style.Center)).DragWindow()
		if !l.leftOpen {
			band.Style(style.Padding(0, 0, 0, l.toggleLeft()+toggleSize+2))
		}
		band.Children(func() {
			if nav := l.slots.Chrome().Nav; nav != nil && !l.leftOpen {
				nav()
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Margin(0, right, gap, left)).Children(func() {
			if view := l.slots.Center(); view != nil {
				view()
			}
			l.statusBar()
		})
	})
}

// statusBar is the center pane's footer: the active tab's status items in
// one compact row under the editor's card, its line above it, hard against
// the right where a status line is read.
func (l *Layout) statusBar() {
	status := l.slots.Chrome().Status
	if status == nil {
		return
	}
	// TODO(mygo 1.0): .BorderColor(aui.TokensOf().BorderSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Height(statusHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 10, 0, 10), style.Gap(8), style.Align(style.Center), style.BorderColor(aui.TokensOf().BorderSubtle), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Box().Style(style.Grow(1))
		status()
	})
}

// sidebar is the left column: window controls and its toggle, the shown
// panel, and the footer that picks the panel. Its edge resizes it with no
// line drawn, which mygo's Split always draws.
func (l *Layout) sidebar() {
	c := ui.Current()
	t := c.Theme()
	panels := l.slots.Panels(slots.Sidebar)
	shown := shownPanel(panels, l.leftPanel)
	// TODO(mygo 1.0): .Width(l.leftWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(l.leftWidth), style.NoShrink(true), style.Height(style.Fill), style.Padding(0, t.Spacing/2, t.Spacing, t.Spacing)).Children(func() {
		edge := ui.Box().Key("sidebar:edge").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(-6), style.Width(8), style.Cursor(style.CursorResizeEW))
		var dragStartX, dragStartW float32
		var dragging bool
		edge.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				dragging = true
				dragStartX = ev.Window.X
				dragStartW = l.leftWidth
			case ui.PointerMove:
				if dragging {
					l.leftWidth = min(max(dragStartW+(ev.Window.X-dragStartX), 180), 480)
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
		head := l.slots.Chrome()
		// TODO(mygo 1.0): .Padding(l.toggleLeft() + toggleSize + 2 - t.Spacing) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Height(headerHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 4, 0, l.toggleLeft()+toggleSize+2-t.Spacing), style.Gap(2), style.Align(style.Center)).DragWindow().Children(func() {
			if head.Nav != nil {
				head.Nav()
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if head.Bar != nil {
			ui.Row().Style(style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 4, 8, 0)).Children(func() { head.Bar() })
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if shown == nil {
			ui.Box().Style(style.Grow(1))
		} else {
			l.restore(shown.ID, shown.Restore)
			ui.Column().Key("sidebar:"+shown.ID).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				shown.View(slots.PanelProps{Reveal: l.reveals[shown.ID]})
			})
		}
		ui.Row().Style(style.Height(36), style.NoShrink(true), style.Width(style.Fill), style.Gap(2), style.Align(style.Center)).Children(func() {
			settingsBtn := button.Button(button.ButtonProps{
				Label: "Settings", Variant: button.ButtonGhost, Size: button.ButtonSm,
				Children: func() { ui.Icon(icon.Settings.SVG()).Style(style.Width(14), style.Height(14)) },
			}).Style(style.Width(28), style.PaddingX(0)).OnClick(func() {
				l.openSettings()
			})
			tooltip.Tooltip(settingsBtn, tooltip.TooltipProps{Text: "Settings"})
			ui.Box().Style(style.Grow(1))
			for i := range panels {
				p := panels[i]
				active := shown != nil && shown.ID == p.ID
				color := style.Palette.TextMuted
				if active {
					color = style.Palette.Text
				}
				btn := button.Button(button.ButtonProps{
					Label: p.Title, Variant: button.ButtonGhost, Size: button.ButtonSm,
					Children: func() { ui.Icon(p.Icon).Style(style.Width(14), style.Height(14), style.TextColor(color)) },
				}).Style(style.Width(28), style.PaddingX(0)).Checked(active).OnClick(func() {
					l.RevealPanel(p.ID)
				})
				tooltip.Tooltip(btn, tooltip.TooltipProps{Text: p.Title})
				if active {
					btn.Style(style.Background(aui.TokensOf().FillSelected))
				}
			}
			if l.notice != "" {
				tooltip.Tooltip(ui.Icon(icon.TriangleAlert.SVG()).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.Warning)), tooltip.TooltipProps{Text: l.notice})
			}
		})
	})
}

// context is the right column: every context panel as a section that
// folds, in one card.
func (l *Layout) context() {
	c := ui.Current()
	t := c.Theme()
	panels := l.slots.Panels(slots.Context)
	// TODO(mygo 1.0): .Width(l.rightWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(l.rightWidth), style.NoShrink(true), style.Height(style.Fill), style.Padding(0, t.Spacing, t.Spacing, t.Spacing/2)).Children(func() {
		ui.Row().Style(style.Height(headerHeight), style.NoShrink(true), style.Width(style.Fill)).DragWindow()
		aui.Card(ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Dividers(style.Rule{Width: 1, Color: aui.TokensOf().BorderSubtle})).Children(func() {
			for i := range panels {
				l.section(panels[i])
			}
		})
	})
}

func (l *Layout) section(p slots.Panel) {
	open := !l.collapsed[p.ID]
	col := ui.Column().Key("context:"+p.ID).Style(style.Width(style.Fill), style.MinHeight(0))
	if open {
		col.Style(style.Grow(float32(max(p.Weight, 1))))
	}
	col.Children(func() {
		ui.Row().Style(style.Height(32), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 6, 0, 10), style.Align(style.Center)).Children(func() {
			head := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(p.Title).Checked(open)
			head.Children(func() {
				aui.Disclosure(open, 12)
				if p.Heading != nil {
					p.Heading()
				} else {
					aui.SectionLabel(p.Title)
				}
			})
			// TODO(mygo 1.0): this handler changes l.collapsed[p.ID], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			head.OnClick(func() {
				l.collapsed[p.ID] = open
				l.changed()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if open && p.Actions != nil {
				ui.Row().Style(style.NoShrink(true), style.Gap(2), style.Align(style.Center)).Children(func() { p.Actions() })
			}
		})
		if !open {
			return
		}
		l.restore(p.ID, p.Restore)
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			p.View(slots.PanelProps{Reveal: l.reveals[p.ID]})
		})
	})
}

func (l *Layout) openSettings() {
	if l.act == nil {
		return
	}
	if cmd := l.act.Lookup("app:open-settings"); cmd != nil && cmd.Main != nil {
		cmd.Main()
	}
}

func (l *Layout) commands(sh *shell.Shell) []actions.Command {
	cmd := func(id, title, keys string, fn func()) actions.Command {
		return actions.Command{ID: id, Title: title, Keys: keys, Main: fn, Run: func(ctx context.Context, _ actions.Args) (string, error) {
			return shell.OnMain(ctx, sh, func() (string, error) { fn(); return "", nil })
		}}
	}
	return []actions.Command{
		cmd("app:toggle-left-sidebar", "Toggle left sidebar", "Ctrl B", func() { l.Toggle(slots.Sidebar) }),
		cmd("app:toggle-right-sidebar", "Toggle right sidebar", "Ctrl Alt B", func() { l.Toggle(slots.Context) }),
		{ID: "screenshot", CLI: true, Run: func(_ context.Context, a actions.Args) (string, error) { return screenshot(sh, a.Params["path"]) }},
	}
}

// Register makes l the window's root and registers its commands until off is called.
func Register(l *Layout, sh *shell.Shell, _ *slots.Registry, act *actions.Service) (off func()) {
	l.act = act
	offs := []func(){
		sh.SetRoot(l.View),
	}
	for _, cmd := range l.commands(sh) {
		offs = append(offs, act.Add(cmd))
	}
	return func() {
		for i := len(offs) - 1; i >= 0; i-- {
			offs[i]()
		}
	}
}

func load() (state, bool) {
	var s state
	if persist.Load(paths.LayoutPath(), &s) {
		return s, true
	}
	var old struct {
		state
		Main           json.RawMessage `json:"main"`
		RecentCommands []string        `json:"recentCommands"`
	}
	if !persist.Load(paths.SessionPath(), &old) {
		return s, false
	}
	if old.Main == nil {
		old.RightOpen = true
	}
	if _, ok := old.PanelStates["command-palette"]; !ok && len(old.RecentCommands) > 0 {
		if old.PanelStates == nil {
			old.PanelStates = map[string]json.RawMessage{}
		}
		old.PanelStates["command-palette"], _ = json.Marshal(old.RecentCommands)
	}
	return old.state, true
}

func shownPanel(panels []slots.Panel, want string) *slots.Panel {
	for i := range panels {
		if panels[i].ID == want {
			return &panels[i]
		}
	}
	if len(panels) > 0 {
		return &panels[0]
	}
	return nil
}

// screenshot writes the window's content as a PNG to path (`screenshot
// path=…`), which needs no screen recording permission. CapturePage hops
// to the main thread itself, so it runs here, off it.
func screenshot(sh *shell.Shell, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("Missing required parameter: path=<absolute .png path>")
	}
	w := sh.Window()
	if w == nil {
		return "", fmt.Errorf("No window is open.")
	}
	data, err := w.CapturePage()
	if err != nil {
		return "", fmt.Errorf("capture the window: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("write screenshot: %w", err)
	}
	return "Saved: " + path, nil
}
