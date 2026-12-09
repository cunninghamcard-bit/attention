package workspace

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/contextmenu"
	"github.com/cunninghamcard-bit/acard-ui/components/input"
	"github.com/cunninghamcard-bit/acard-ui/components/tooltip"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
	auiicon "github.com/cunninghamcard-bit/attention/native/ui/icon"
)

// ActiveCardBox is where the active tab's card drew its body last frame,
// in the window's layout coordinates; empty before the card was drawn.
func (ws *Workspace) ActiveCardBox() ui.Rect { return ws.activePane().bodyBounds }

// view is the center (RFC §5.8: it reads state, never the disk): the
// shown item's cards, side by side as its tree splits them.
func (ws *Workspace) view() {
	ws.flush()
	ws.reclaim()
	cards := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() { ws.splitView(ws.root) })
	ws.cardsBox = cards.LayoutBounds()
	ws.focusPressed()
}

// focusPressed focuses the card a press went down in, the one card that
// did not see it outside: a click on an editor or a web view's page
// focuses its card as one on the card's chrome does.
func (ws *Workspace) focusPressed() {
	gs := ws.groups()
	if !slices.ContainsFunc(gs, func(g *pane) bool { return g.pressedOutside }) {
		return
	}
	for _, g := range gs {
		if !g.pressedOutside {
			ws.focusGroup(g)
			return
		}
	}
}

// splitView draws n: a card, or its children as cards with a gap between
// them, sized by their shares; dragging a gap moves the share across it.
// mygo's splits draw a line in the gap, which cards do not want.
func (ws *Workspace) splitView(n *node) {
	c := ui.Current()
	if n.group != nil {
		ws.paneView(n.group)
		return
	}
	kids := append([]*node(nil), n.children...)
	if len(kids) == 1 {
		ws.splitView(kids[0])
		return
	}
	across := n.dir != horizontal
	box := ui.Column()
	if across {
		box = ui.Row()
	}
	box.Key(fmt.Sprintf("split-%p", n)).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	gap := c.Theme().Spacing
	b := box.Bounds()
	total := b.H
	if across {
		total = b.W
	}
	total -= gap * float32(len(kids)-1)
	shares := n.shares()
	box.Children(func() {
		for i, ch := range kids {
			if i > 0 {
				ws.gapHandle(n, kids, shares, i, total, across)
			}
			cell := ui.Column().Key(fmt.Sprintf("cell-%p", ch)).Style(s.Grow(shares[i]), s.MinWidth(0), s.MinHeight(0))
			if across {
				cell.Style(s.Width(0), s.Height(s.Fill))
			} else {
				cell.Style(s.Height(0), s.Width(s.Fill))
			}
			cell.Children(func() { ws.splitView(ch) })
		}
	})
}

func (ws *Workspace) gapHandle(n *node, kids []*node, shares []float32, i int, total float32, across bool) {
	c := ui.Current()
	gap := c.Theme().Spacing
	h := ui.Box().Key(fmt.Sprintf("gap-%p-%d", n, i)).Style(s.NoShrink(true))
	if across {
		h.Style(s.Width(gap), s.Height(s.Fill), s.Cursor(s.CursorResizeEW))
	} else {
		h.Style(s.Height(gap), s.Width(s.Fill), s.Cursor(s.CursorResizeNS))
	}
	var dragging bool
	var lastPos float32
	h.OnPointer(func(ev ui.PointerEvent) {
		pos := ev.Window.Y
		if across {
			pos = ev.Window.X
		}
		switch ev.Kind {
		case ui.PointerPress:
			dragging = true
			lastPos = pos
		case ui.PointerMove:
			if !dragging || total <= 0 {
				return
			}
			d := pos - lastPos
			lastPos = pos
			if d == 0 {
				return
			}
			moved := d / total * 100
			a, z := shares[i-1]+moved, shares[i]-moved
			if a < 10 || z < 10 {
				return
			}
			shares[i-1], shares[i] = a, z
			for k, ch := range kids {
				ch.dim = shares[k]
			}
			if ws.saveSoon != nil {
				ws.saveSoon()
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	})
}

func (ws *Workspace) paneView(p *pane) {
	focused := p == ws.activePane()
	alone := len(ws.groups()) == 1
	card := aui.Card(ui.Column().Key(fmt.Sprintf("group-%d", p.id)).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)))
	if focused && !alone {
		card.Style(s.BorderWidth(2), s.BorderColor(aui.TokensOf().AccentBorder))
	}
	card.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			ws.focusGroup(p)
		}
	})
	card.Children(func() {
		side := p.dropSide
		body := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
			if tb := p.current(); tb == nil {
				ws.startPage()
			} else {
				ws.tabBody(p, tb, focused || alone)
			}
			if side != "" {
				b := p.bodyBounds
				dropOverlay(side, b.W, b.H)
			}
		})
		p.dropSide, p.bodyBounds = "", body.LayoutBounds()
		body.OnDragOver(func(_ *pane, over bool) {
			if !over {
				p.dropSide = ""
			}
		})
		body.OnDragMove(func(_ *pane, at ui.Point) {
			p.dropSide = dropSide(at.X, at.Y, p.bodyBounds.W, p.bodyBounds.H)
		})
		body.OnDrop(func(dragged *pane, at ui.Point) {
			side := dropSide(at.X, at.Y, p.bodyBounds.W, p.bodyBounds.H)
			ws.later(func() { ws.dropOn(dragged, p, side) })
		})
	})
}

// tabsPanel is the sidebar's list (RFC 0003 §4, §9): the pinned area,
// its folders and items; New tab; then the list's items. A row dropped on
// another goes before it, one dropped on a folder into it, one dropped
// below an area at its end.
func (ws *Workspace) tabsPanel(_ slots.PanelProps) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for _, p := range ws.pins {
				if p.folder == nil {
					ws.itemRow(p.item, 0)
					continue
				}
				ws.folderRow(p.folder)
				if !p.folder.closed {
					for _, it := range p.folder.items {
						ws.itemRow(it, 1)
					}
				}
			}
			ws.dropEnd("pins-end", 10, func() spot { return spot{pinned: true, i: len(ws.pins)} })
			aui.SidebarItem(aui.SidebarItemProps{Key: "new-tab", Label: "New tab", Icon: icon.Plus.SVG()}).OnClick(func() {
				ws.sl.OpenPalette(omniboxNewID)
			})
			ui.Box().Style(s.Height(1), s.NoShrink(true), s.Width(s.Fill), s.Margin(4, 8), s.Background(aui.TokensOf().BorderSubtle))
			for _, it := range ws.shownItems() {
				ws.itemRow(it, 0)
			}
			ws.dropEnd("tabs-end", 48, func() spot { return spot{i: len(ws.items)} })
		})
	})
}

func (ws *Workspace) dropEnd(key string, height float32, to func() spot) {
	overSig := ui.NewSignal(false)
	end := ui.Box().Key(key).Style(
		s.Width(s.Fill), s.Height(height), s.Radius(6),
		s.Background(func() s.Color {
			if overSig.Get() {
				return aui.TokensOf().FillAccent
			}
			return s.Color{}
		}),
	)
	end.OnDragOver(func(_ *pane, over bool) { overSig.Set(over) })
	end.OnDrop(func(dragged *pane, _ ui.Point) {
		overSig.Set(false)
		ws.later(func() { ws.moveCard(dragged, to()) })
	})
}

func (ws *Workspace) folderRow(f *folder) {
	key := fmt.Sprintf("folder-%p", f)
	if ws.renaming == f {
		draftSig := ui.NewSignal(ws.renameDraft)
		ui.Effect(func() { ws.renameDraft = draftSig.Get() })
		ui.Row().Key(key).Style(s.Height(34), s.Width(s.Fill), s.Padding(0, 6, 0, 6), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				field := input.Input(draftSig, input.InputProps{Placeholder: "Tab group name"})
				field.Label("Tab group name").AutoFocus()
				field.OnSubmit(func() {
					if name := strings.TrimSpace(draftSig.Peek()); name != "" {
						f.title = name
					}
					ws.renaming = nil
					ws.changed()
				})
				field.OnShortcut(0, ui.KeyEscape, func() {
					ws.renaming = nil
				})
			})
		})
		return
	}
	row := aui.SideRow(aui.SideRowProps{Key: key, Height: 34})
	row.Label(f.title).Children(func() {
		aui.Disclosure(!f.closed, 12)
		ink := s.Palette.TextMuted
		if col, ok := aui.ParseColor(f.color); ok {
			ink = col
		}
		glyph := icon.Folder.SVG()
		if !f.closed {
			glyph = icon.FolderOpen.SVG()
		}
		ui.Icon(glyph).Style(s.Width(16), s.Height(16), s.TextColor(ink), s.NoShrink(true))
		ui.Text(f.title).Style(s.FontSize(13), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
	})
	row.ContextMenu(func(m *ui.Menu) {
		nativeMenu(m, []aui.MenuItem{
			{Label: "Rename", OnClick: func() { ws.renaming, ws.renameDraft = f, f.title }},
			{Label: "Delete tab group", OnClick: func() { ws.later(func() { ws.deleteFolder(f) }) }},
		})
	})
	row.OnClick(func() {
		f.closed = !f.closed
		ws.changed()
	})
	row.OnDrop(func(dragged *pane, _ ui.Point) {
		ws.later(func() { ws.moveCard(dragged, spot{pinned: true, folder: f, i: len(f.items)}) })
	})
}

// itemRow is one item of the list, depth folders in: a tab's row, or a
// split's. A pinned tab's close parks it.
func (ws *Workspace) itemRow(it *node, depth int) {
	var cards []*pane
	for _, g := range it.groups(nil) {
		if len(g.tabs) > 0 || g.parked != nil {
			cards = append(cards, g)
		}
	}
	if len(cards) == 0 {
		return
	}
	selected := it == ws.root
	hook := func(el ui.Element, g *pane) {
		el.Drag(g)
		el.ContextMenu(func(m *ui.Menu) { nativeMenu(m, ws.rowMenu(it, g)) })
		el.OnClick(func() {
			ws.later(func() {
				ws.showItem(it)
				ws.focusGroup(g)
			})
		})
	}
	var row ui.Element
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 0, float32(depth)*14)).Children(func() {
		if len(cards) == 1 {
			g := cards[0]
			f := ws.cardFace(g)
			props := aui.TabRowProps{Key: fmt.Sprintf("card-%d", g.id), Title: f.title, Tooltip: f.tip,
				Icon: f.glyph, IconColor: f.color, Selected: selected, Muted: f.missing}
			if g.parked == nil {
				props.CloseLabel = "Close " + f.title
				props.OnClose = func() { ws.later(func() { ws.closeTabs(slices.Clone(g.tabs)) }) }
			}
			row = aui.TabRow(props)
			hook(row, g)
			return
		}
		parts := make([]aui.SplitPart, len(cards))
		focus := ws.activePane()
		for k, g := range cards {
			f := ws.cardFace(g)
			parts[k] = aui.SplitPart{Key: fmt.Sprintf("card-%d", g.id), Title: f.title, Icon: f.glyph, IconColor: f.color,
				Focused: g == focus}
			if g.parked == nil {
				parts[k].CloseLabel = "Close " + f.title
				parts[k].OnClose = func() { ws.later(func() { ws.closeTabs(slices.Clone(g.tabs)) }) }
			}
		}
		var els []ui.Element
		row, els = aui.SplitRow(fmt.Sprintf("split-row-%p", it), selected, parts)
		for k, el := range els {
			hook(el, cards[k])
		}
	})
	row.OnDrop(func(dragged *pane, _ ui.Point) {
		if at, ok := ws.locate(it); ok {
			ws.later(func() { ws.moveCard(dragged, at) })
		}
	})
}

// rowMenu is a row's menu: its tab's, then pinning and the folders it can
// move to.
func (ws *Workspace) rowMenu(it *node, g *pane) []aui.MenuItem {
	var items []aui.MenuItem
	if tb := g.current(); tb != nil {
		items = append(ws.tabMenu(g, tb), aui.MenuItem{Separator: true})
	}
	later := func(fn func()) func() { return func() { ws.later(fn) } }
	if !ws.isPinned(it) {
		return append(items, aui.MenuItem{Label: "Pin", Icon: auiicon.Must("bookmark"), OnClick: later(func() { ws.pinItem(it) })})
	}
	items = append(items,
		aui.MenuItem{Label: "Unpin", Icon: icon.ArrowDown.SVG(), OnClick: later(func() { ws.unpinItem(it) })},
		aui.MenuItem{Label: "Remove from pinned", Icon: icon.X.SVG(), Danger: true, OnClick: later(func() { ws.forget(it) })},
		aui.MenuItem{Separator: true},
		aui.MenuItem{Label: "Move to new tab group", Icon: auiicon.Must("folder-plus"), OnClick: later(func() {
			f := ws.newFolder()
			ws.moveItem(it, spot{pinned: true, folder: f})
		})},
	)
	for _, p := range ws.pins {
		if f := p.folder; f != nil {
			items = append(items, aui.MenuItem{Label: "Move to " + f.title, Icon: icon.Folder.SVG(), OnClick: later(func() {
				ws.moveItem(it, spot{pinned: true, folder: f, i: len(f.items)})
			})})
		}
	}
	return items
}

// rowFace is how a card shows in the list.
type rowFace struct {
	title, tip string
	glyph      *ui.SVG
	color      s.Color
	missing    bool
}

// cardFace is how card g shows in the list: its tab's face, or, parked,
// what it reopens.
func (ws *Workspace) cardFace(g *pane) rowFace {
	c := ui.Current()
	if pk := g.parked; pk != nil {
		f := rowFace{title: parkedTitle(*pk), tip: pk.entry, glyph: icon.Globe.SVG()}
		if _, ok := ws.parkedProject(*pk); ok {
			f.tip = ws.display(pk.entry)
		}
		if _, page := tabtypes.PageKind(pk.entry); !page && !tabtypes.WebAddress(pk.entry) {
			if icons := ws.app.Icons(); icons.Show {
				f.glyph, f.color = icons.For(f.title), icons.Color(f.title, c.Theme().Dark)
			} else {
				f.glyph = nil
			}
		}
		return f
	}
	tb := g.current()
	f := rowFace{missing: tb.isMissing()}
	f.title, f.tip, f.glyph, f.color = ws.face(tb)
	return f
}

// face is how tb shows in the list: its title, tooltip, icon and the
// icon's color (the zero color follows the text).
func (ws *Workspace) face(tb *tab) (title, tip string, glyph *ui.SVG, color s.Color) {
	c := ui.Current()
	title, tip = tb.title, tb.title
	if tb.isMissing() {
		title += " (deleted)"
	}
	if tb.empty {
		return title, tip, icon.Globe.SVG(), s.Color{}
	}
	glyph = ws.tabIcon(tb)
	if !tb.page() {
		tip = ws.display(tb.path)
		if icons := ws.app.Icons(); !icons.Show {
			glyph = nil
		} else {
			color = icons.Color(tb.title, c.Theme().Dark)
		}
	}
	return title, tip, glyph, color
}

// tint is the window's tint: the active tab's project color.
// headNav is Back and Forward for the active tab, beside the window
// controls.
func (ws *Workspace) headNav() {
	tb := ws.activeTab()
	nav := func(label string, glyph *ui.SVG, delta, n int) {
		// Disabled draws the icon muted, as attention's aria-disabled
		// clickable-icon; enabled draws it in the text colour.
		b := button.Button(button.ButtonProps{
			Label: label, Variant: button.ButtonGhost, Size: button.ButtonSm, Disabled: n == 0, Height: 24,
			Children: func() {
				attrs := []s.Attr{s.Width(14), s.Height(14)}
				if n > 0 {
					attrs = append(attrs, s.TextColor(s.Palette.Text))
				}
				ui.Icon(glyph).Style(attrs...)
			},
		}).Style(s.Width(24), s.PaddingX(0)).OnClick(func() {
			ws.later(func() { ws.goHistory(tb, delta) })
		})
		tooltip.Tooltip(b, tooltip.TooltipProps{Text: label})
	}
	back, forward := 0, 0
	if tb != nil {
		back, forward = len(tb.back), len(tb.forward)
	}
	nav("Back", icon.ArrowLeft.SVG(), -1, back)
	nav("Forward", icon.ArrowRight.SVG(), 1, forward)
}

// addressBar is the active tab's address: its folders muted, then its
// name (FileView.renderBreadcrumbs), or its type's own Header; then its
// type's Actions and More options. A press on the address opens the
// omnibox.
func (ws *Workspace) addressBar() {
	props := aui.AddressBarProps{OnClick: func() { ws.sl.OpenPalette(omniboxID) }}
	tb := ws.activeTab()
	if tb == nil || tb.empty {
		props.Name, props.Icon = "Search or enter address", icon.Search.SVG()
		aui.AddressBar(props)
		return
	}
	p := ws.activePane()
	tt, ok := ws.tabTypes.Get(tb.typeID)
	tp := ws.props(tb, true)
	if ok && tt.Header != nil {
		props.Body = func() { tt.Header(tp) }
	}
	if tb.page() {
		props.Name, props.Icon = tb.title, ws.tabIcon(tb)
	} else {
		parts := strings.Split(ws.display(tb.path), "/")
		if len(parts) > 1 {
			props.Prefix = strings.Join(parts[:len(parts)-1], "/") + "/"
		}
		props.Name, props.Locked = tb.title, true
	}
	props.Trailing = func() {
		if ok && tt.Actions != nil {
			tt.Actions(tp)
		}
		ws.moreMenu(p, tb, tt)
	}
	aui.AddressBar(props)
}

// moreMenu is the address bar's More options: Arc's context menu on a bare
// ellipsis, which opens on a press of the target it wraps
// (WorkspaceLeaf.onOpenTabHeaderMenu). Arc's dropdown menu is a bordered
// chip carrying a label and a chevron, which the address bar's trailer has
// no room for, and a popover would hand-roll the rows the context menu
// already draws.
func (ws *Workspace) moreMenu(p *pane, tb *tab, tt tabtypes.TabType) {
	tok := tokens.TokensOf()
	var items []contextmenu.ContextMenuItem
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, it := range ws.paneMenu(p, tb, tt) {
		if it.Separator {
			continue
		}
		item := contextmenu.ContextMenuItem{Label: it.Label, OnSelect: it.OnClick, Disabled: it.Disabled,
			Destructive: it.Danger, Checked: it.Checked}
		if it.Icon != nil {
			glyph := it.Icon
			item.Icon = func() { ui.Icon(glyph).Style(s.Width(16), s.Height(16)) }
		}
		items = append(items, item)
	}
	menu := contextmenu.ContextMenu(nil, contextmenu.ContextMenuProps{Label: "More options", Items: items,
		Children: func() {
			ui.Row().Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icon.Ellipsis.SVG()).Style(s.Width(16), s.Height(16), s.TextColor(tok.TextSecondary))
			})
		}})
	// No Key on the target: rekeying the element the component keeps its
	// open state on opens and closes the menu in the same frame.
	tooltip.Tooltip(menu, tooltip.TooltipProps{Text: "More options"})
}

// tabMenu is a tab's context menu: Close and Close others, then More
// options' (WorkspaceLeaf.onOpenTabHeaderMenu).
func (ws *Workspace) tabMenu(p *pane, tb *tab) []aui.MenuItem {
	items := []aui.MenuItem{{Label: "Close", Icon: icon.X.SVG(), OnClick: func() {
		ws.later(func() { ws.closeTabs([]*tab{tb}) })
	}}}
	if len(ws.allGroups()) > 1 {
		items = append(items, aui.MenuItem{Label: "Close others", Icon: icon.X.SVG(), OnClick: func() {
			var others []*tab
			for _, g := range ws.allGroups() {
				for _, o := range g.tabs {
					if o != tb {
						others = append(others, o)
					}
				}
			}
			ws.later(func() { ws.closeTabs(others) })
		}})
	}
	if tb.empty {
		return items
	}
	tt, _ := ws.tabTypes.Get(tb.typeID)
	return append(append(items, aui.MenuItem{Separator: true}), ws.paneMenu(p, tb, tt)...)
}

// tabBody draws the tab's type's body (the tab.body slot, keyed by the
// type's ID), under a banner while the file is missing.
func (ws *Workspace) tabBody(p *pane, tb *tab, focused bool) {
	if tb.empty {
		ws.startPage()
		return
	}
	tt, ok := ws.tabTypes.Get(tb.typeID)
	props := ws.props(tb, focused)
	app := ws.app.Settings()
	if tb.isMissing() {
		banner("This file was deleted or moved. The last loaded content is shown.", s.Palette.Warning)
	}
	if !ok {
		centered("No viewer for this file.")
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if app.ShowInline && !tb.page() {
		ui.Text(tb.title).Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.Padding(16, 24, 4, 24))
	}
	tt.Body(props)
}

// paneMenu is More options: the tab type's items, then attention's pane
// and file items (ItemView.onPaneMenu, the workspace's file-menu).
func (ws *Workspace) paneMenu(p *pane, tb *tab, tt tabtypes.TabType) []aui.MenuItem {
	var items []aui.MenuItem
	if tt.Menu != nil {
		for _, it := range tt.Menu(tb.id) {
			items = append(items, aui.MenuItem{Label: it.Title, Icon: it.Icon, Checked: it.Checked, OnClick: it.Run})
		}
		if len(items) > 0 {
			items = append(items, aui.MenuItem{Separator: true})
		}
	}
	split := func(dir direction) func() {
		return func() {
			ws.later(func() {
				if g := ws.groupOf(tb); g != nil {
					ws.activeGroup, g.active = g, g.indexOf(tb)
					ws.split(dir)
				}
			})
		}
	}
	path := tb.path
	items = append(items,
		aui.MenuItem{Label: "Split right", Icon: auiicon.Must("separator-vertical"), OnClick: split(vertical)},
		aui.MenuItem{Label: "Split down", Icon: auiicon.Must("separator-horizontal"), OnClick: split(horizontal)},
	)
	if tb.page() {
		return items
	}
	return append(items,
		aui.MenuItem{Separator: true},
		aui.MenuItem{Label: "Copy path", Icon: icon.Copy.SVG(), OnClick: func() { mygo.Clipboard.WriteText(ws.display(path)) }},
		aui.MenuItem{Label: "Copy absolute path", Icon: auiicon.Must("hard-drive"), OnClick: func() { mygo.Clipboard.WriteText(path) }},
		aui.MenuItem{Separator: true},
		aui.MenuItem{Label: "Open in default app", Icon: icon.ArrowUpRight.SVG(), OnClick: func() { go func() { _ = mygo.Shell.OpenPath(path) }() }},
		aui.MenuItem{Label: "Show in system explorer", Icon: icon.Files.SVG(), OnClick: func() { go mygo.Shell.ShowItemInFolder(path) }},
	)
}

// ---- status line ------------------------------------------------------------

// tabStatus is the active tab's status items, its type's.
func (ws *Workspace) tabStatus() {
	tb := ws.activeTab()
	if tb == nil || tb.empty || tb.page() {
		return
	}
	if tt, ok := ws.tabTypes.Get(tb.typeID); ok && tt.Status != nil {
		tt.Status(ws.props(tb, true))
	}
}

// tabIcon is a tab's icon: its type's, a file's by its name, a new tab's
// globe.
func (ws *Workspace) tabIcon(tb *tab) *ui.SVG {
	if tb.empty {
		return icon.Globe.SVG()
	}
	if tt, ok := ws.tabTypes.Get(tb.typeID); ok && tt.Icon != nil {
		return tt.Icon
	}
	return ws.app.Icons().For(tb.title)
}

// nativeMenu fills a context menu with items.
func nativeMenu(m *ui.Menu, items []aui.MenuItem) {
	for _, it := range items {
		if it.Separator {
			m.Separator()
			continue
		}
		mi := m.Item(it.Label).Checked(it.Checked).Disabled(it.Disabled)
		if it.OnClick != nil {
			fn := it.OnClick
			mi.OnClick(fn)
		}
	}
}

func banner(text string, color s.Color) {
	ui.Row().Style(s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(icon.TriangleAlert.SVG()).Style(s.Width(14), s.Height(14), s.TextColor(color))
		ui.Text(text).Style(s.FontSize(12))
	})
}

func centered(text string) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(text).Style(s.TextColor(s.Palette.TextMuted))
	})
}
