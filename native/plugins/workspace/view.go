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
func (ws *Workspace) view(c *ui.Context) {
	ws.flush()
	ws.reclaim()
	cards := ui.Column(c).Grow(1).Fill().MinWidth(0).MinHeight(0).Children(func() { ws.splitView(c, ws.root) })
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
func (ws *Workspace) splitView(c *ui.Context, n *node) {
	if n.group != nil {
		ws.paneView(c, n.group)
		return
	}
	kids := append([]*node(nil), n.children...)
	if len(kids) == 1 {
		ws.splitView(c, kids[0])
		return
	}
	across := n.dir != horizontal
	box := ui.Column(c)
	if across {
		box = ui.Row(c)
	}
	box.Key(fmt.Sprintf("split-%p", n)).Grow(1).Fill().MinWidth(0).MinHeight(0)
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
				ws.gapHandle(c, n, kids, shares, i, total, across)
			}
			cell := ui.Column(c).Key(fmt.Sprintf("cell-%p", ch)).Grow(shares[i]).MinWidth(0).MinHeight(0)
			if across {
				cell.Width(0).FillHeight()
			} else {
				cell.Height(0).FillWidth()
			}
			cell.Children(func() { ws.splitView(c, ch) })
		}
	})
}

// gapHandle is the gap before kids[i]: dragged, it moves share between
// kids[i-1] and kids[i], each keeping at least a tenth.
func (ws *Workspace) gapHandle(c *ui.Context, n *node, kids []*node, shares []float32, i int, total float32, across bool) {
	gap := c.Theme().Spacing
	h := ui.Box(c).Key(fmt.Sprintf("gap-%p-%d", n, i)).Shrink(0)
	if across {
		h.Width(gap).FillHeight().Cursor(ui.CursorResizeEW)
	} else {
		h.Height(gap).FillWidth().Cursor(ui.CursorResizeNS)
	}
	dx, dy, held := h.Dragged()
	d := dy
	if across {
		d = dx
	}
	if !held || d == 0 || total <= 0 {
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
}

// paneView is a card: its tab's body, or the empty page, and where a tab
// dragged over it would land. In a split the focused card is ringed.
func (ws *Workspace) paneView(c *ui.Context, p *pane) {
	focused := p == ws.activePane()
	alone := len(ws.groups()) == 1
	card := aui.Card(c, ui.Column(c).Key(fmt.Sprintf("group-%d", p.id)).Grow(1).Fill().MinWidth(0).MinHeight(0))
	if focused && !alone {
		card.Border(2, aui.TokensOf(c).AccentBorder)
	}
	p.pressedOutside = card.PressedOutside()
	card.Children(func() {
		side := p.dropSide
		body := ui.Column(c).Grow(1).Fill().MinHeight(0).Children(func() {
			if tb := p.current(); tb == nil {
				ws.startPage(c)
			} else {
				ws.tabBody(c, p, tb, focused || alone)
			}
			if side != "" {
				b := p.bodyBounds
				dropOverlay(c, side, b.W, b.H)
			}
		})
		// The overlay follows the drag a frame behind: where it lands is
		// known once the body has its box.
		p.dropSide, p.bodyBounds = "", body.LayoutBounds()
		if _, over := ui.DragOver[*pane](body); over {
			x, y, _ := body.PointerPosition()
			p.dropSide = dropSide(x, y, p.bodyBounds.W, p.bodyBounds.H)
		}
		if dragged, ok := ui.Drop[*pane](body); ok {
			x, y, _ := body.PointerPosition()
			side := dropSide(x, y, p.bodyBounds.W, p.bodyBounds.H)
			ws.later(func() { ws.dropOn(dragged, p, side) })
		}
	})
}

// tabsPanel is the sidebar's list (RFC 0003 §4, §9): the pinned area,
// its folders and items; New tab; then the list's items. A row dropped on
// another goes before it, one dropped on a folder into it, one dropped
// below an area at its end.
func (ws *Workspace) tabsPanel(c *ui.Context, _ slots.PanelProps) {
	ui.Scroll(c).Fill().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, p := range ws.pins {
				if p.folder == nil {
					ws.itemRow(c, p.item, 0)
					continue
				}
				ws.folderRow(c, p.folder)
				if !p.folder.closed {
					for _, it := range p.folder.items {
						ws.itemRow(c, it, 1)
					}
				}
			}
			ws.dropEnd(c, "pins-end", 10, func() spot { return spot{pinned: true, i: len(ws.pins)} })
			if aui.SidebarItem(c, aui.SidebarItemProps{Key: "new-tab", Label: "New tab", Icon: icon.Plus.SVG()}).Clicked() {
				ws.sl.OpenPalette(omniboxNewID)
			}
			ui.Box(c).Height(1).Shrink(0).FillWidth().Margin(4, 8).Background(aui.TokensOf(c).BorderSubtle)
			for _, it := range ws.shownItems() {
				ws.itemRow(c, it, 0)
			}
			ws.dropEnd(c, "tabs-end", 48, func() spot { return spot{i: len(ws.items)} })
		})
	})
}

// dropEnd is the room below an area of the list, where a dropped row
// goes to.
func (ws *Workspace) dropEnd(c *ui.Context, key string, height float32, to func() spot) {
	end := ui.Box(c).Key(key).FillWidth().Height(height).Radius(6)
	if _, over := ui.DragOver[*pane](end); over {
		end.Background(aui.TokensOf(c).FillAccent)
	}
	if dragged, ok := ui.Drop[*pane](end); ok {
		ws.later(func() { ws.moveCard(dragged, to()) })
	}
}

// folderRow is a folder of the pinned area: a click folds it, its menu
// renames or deletes it, a row dropped on it goes in.
func (ws *Workspace) folderRow(c *ui.Context, f *folder) {
	t := c.Theme()
	key := fmt.Sprintf("folder-%p", f)
	if ws.renaming == f {
		ui.Row(c).Key(key).Height(34).FillWidth().PaddingX(6).AlignItems(ui.Center).Children(func() {
			var field ui.Element
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				field = input.Input(c, &ws.renameDraft, input.InputProps{Placeholder: "Tab group name"}).Label("Tab group name").AutoFocus()
			})
			switch {
			case field.Submitted():
				if name := strings.TrimSpace(ws.renameDraft); name != "" {
					f.title = name
				}
				ws.renaming = nil
				ws.changed()
			case c.Shortcut(0, ui.KeyEscape):
				ws.renaming = nil
			}
		})
		return
	}
	row := aui.SideRow(c, aui.SideRowProps{Key: key, Height: 34})
	row.Label(f.title).Children(func() {
		aui.Disclosure(c, !f.closed, 12)
		ink := t.TextMuted
		if col, ok := aui.ParseColor(f.color); ok {
			ink = col
		}
		glyph := icon.Folder.SVG()
		if !f.closed {
			glyph = icon.FolderOpen.SVG()
		}
		ui.Icon(c, glyph).Size(16, 16).TextColor(ink).Shrink(0)
		ui.Text(c, f.title).FontSize(13).FontWeight(500).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
	})
	row.ContextMenu(func(m *ui.Menu) {
		nativeMenu(m, []aui.MenuItem{
			{Label: "Rename", OnClick: func() { ws.renaming, ws.renameDraft = f, f.title }},
			{Label: "Delete tab group", OnClick: func() { ws.later(func() { ws.deleteFolder(f) }) }},
		})
	})
	if row.Clicked() {
		f.closed = !f.closed
		ws.changed()
	}
	if dragged, ok := ui.Drop[*pane](row); ok {
		ws.later(func() { ws.moveCard(dragged, spot{pinned: true, folder: f, i: len(f.items)}) })
	}
}

// itemRow is one item of the list, depth folders in: a tab's row, or a
// split's. A pinned tab's close parks it.
func (ws *Workspace) itemRow(c *ui.Context, it *node, depth int) {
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
		if el.Clicked() {
			ws.later(func() {
				ws.showItem(it)
				ws.focusGroup(g)
			})
		}
	}
	var row ui.Element
	ui.Column(c).FillWidth().Padding(0, 0, 0, float32(depth)*14).Children(func() {
		if len(cards) == 1 {
			g := cards[0]
			f := ws.cardFace(c, g)
			props := aui.TabRowProps{Key: fmt.Sprintf("card-%d", g.id), Title: f.title, Tooltip: f.tip,
				Icon: f.glyph, IconColor: f.color, Selected: selected, Muted: f.missing}
			if g.parked == nil {
				props.CloseLabel = "Close " + f.title
				props.OnClose = func() { ws.later(func() { ws.closeTabs(slices.Clone(g.tabs)) }) }
			}
			row = aui.TabRow(c, props)
			hook(row, g)
			return
		}
		parts := make([]aui.SplitPart, len(cards))
		focus := ws.activePane()
		for k, g := range cards {
			f := ws.cardFace(c, g)
			parts[k] = aui.SplitPart{Key: fmt.Sprintf("card-%d", g.id), Title: f.title, Icon: f.glyph, IconColor: f.color,
				Focused: g == focus}
			if g.parked == nil {
				parts[k].CloseLabel = "Close " + f.title
				parts[k].OnClose = func() { ws.later(func() { ws.closeTabs(slices.Clone(g.tabs)) }) }
			}
		}
		var els []ui.Element
		row, els = aui.SplitRow(c, fmt.Sprintf("split-row-%p", it), selected, parts)
		for k, el := range els {
			hook(el, cards[k])
		}
	})
	if dragged, ok := ui.Drop[*pane](row); ok {
		if at, ok := ws.locate(it); ok {
			ws.later(func() { ws.moveCard(dragged, at) })
		}
	}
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
	color      ui.Color
	missing    bool
}

// cardFace is how card g shows in the list: its tab's face, or, parked,
// what it reopens.
func (ws *Workspace) cardFace(c *ui.Context, g *pane) rowFace {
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
	f.title, f.tip, f.glyph, f.color = ws.face(c, tb)
	return f
}

// face is how tb shows in the list: its title, tooltip, icon and the
// icon's color (the zero color follows the text).
func (ws *Workspace) face(c *ui.Context, tb *tab) (title, tip string, glyph *ui.SVG, color ui.Color) {
	title, tip = tb.title, tb.title
	if tb.isMissing() {
		title += " (deleted)"
	}
	if tb.empty {
		return title, tip, icon.Globe.SVG(), ui.Color{}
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
func (ws *Workspace) headNav(c *ui.Context) {
	t := c.Theme()
	tb := ws.activeTab()
	nav := func(label string, glyph *ui.SVG, delta, n int) {
		// Disabled draws the icon muted, as attention's aria-disabled
		// clickable-icon; enabled draws it in the text colour.
		b := button.Button(c, button.ButtonProps{Label: label, Variant: button.ButtonGhost, Size: button.ButtonSm, Disabled: n == 0,
			Children: func() {
				ic := ui.Icon(c, glyph).Size(14, 14)
				if n > 0 {
					ic.TextColor(t.Text)
				}
			}}).Size(24, 24).MinHeight(24).PaddingX(0)
		tooltip.Tooltip(c, b, tooltip.TooltipProps{Text: label})
		if b.Clicked() {
			ws.later(func() { ws.goHistory(tb, delta) })
		}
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
func (ws *Workspace) addressBar(c *ui.Context) {
	props := aui.AddressBarProps{OnClick: func() { ws.sl.OpenPalette(omniboxID) }}
	tb := ws.activeTab()
	if tb == nil || tb.empty {
		props.Name, props.Icon = "Search or enter address", icon.Search.SVG()
		aui.AddressBar(c, props)
		return
	}
	p := ws.activePane()
	tt, ok := ws.tabTypes.Get(tb.typeID)
	tp := ws.props(tb, true)
	if ok && tt.Header != nil {
		props.Body = func() { tt.Header(c, tp) }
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
			tt.Actions(c, tp)
		}
		ws.moreMenu(c, p, tb, tt)
	}
	aui.AddressBar(c, props)
}

// moreMenu is the address bar's More options: Arc's context menu on a bare
// ellipsis, which opens on a press of the target it wraps
// (WorkspaceLeaf.onOpenTabHeaderMenu). Arc's dropdown menu is a bordered
// chip carrying a label and a chevron, which the address bar's trailer has
// no room for, and a popover would hand-roll the rows the context menu
// already draws.
func (ws *Workspace) moreMenu(c *ui.Context, p *pane, tb *tab, tt tabtypes.TabType) {
	tok := tokens.TokensOf(c)
	var items []contextmenu.ContextMenuItem
	for _, it := range ws.paneMenu(p, tb, tt) {
		if it.Separator {
			continue
		}
		item := contextmenu.ContextMenuItem{Label: it.Label, OnSelect: it.OnClick, Disabled: it.Disabled,
			Destructive: it.Danger, Checked: it.Checked}
		if it.Icon != nil {
			glyph := it.Icon
			item.Icon = func() { ui.Icon(c, glyph).Size(16, 16) }
		}
		items = append(items, item)
	}
	// Arc's context menu has no separator field, so the pane menu's groups
	// run together; the rows keep their icons, checks and danger tint.
	menu := contextmenu.ContextMenu(c, nil, contextmenu.ContextMenuProps{Label: "More options", Items: items,
		Children: func() {
			ui.Row(c).Size(24, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, icon.Ellipsis.SVG()).Size(16, 16).TextColor(tok.TextSecondary)
			})
		}})
	// No Key on the target: rekeying the element the component keeps its
	// open state on opens and closes the menu in the same frame.
	tooltip.Tooltip(c, menu, tooltip.TooltipProps{Text: "More options"})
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
func (ws *Workspace) tabBody(c *ui.Context, p *pane, tb *tab, focused bool) {
	t := c.Theme()
	if tb.empty {
		ws.startPage(c)
		return
	}
	tt, ok := ws.tabTypes.Get(tb.typeID)
	props := ws.props(tb, focused)
	app := ws.app.Settings()
	if tb.isMissing() {
		banner(c, "This file was deleted or moved. The last loaded content is shown.", t.Warning)
	}
	if !ok {
		centered(c, "No viewer for this file.")
		return
	}
	if app.ShowInline && !tb.page() {
		ui.Text(c, tb.title).FontSize(22).Bold().TextColor(t.Text).Padding(16, 24, 4, 24)
	}
	tt.Body(c, props)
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
func (ws *Workspace) tabStatus(c *ui.Context) {
	tb := ws.activeTab()
	if tb == nil || tb.empty || tb.page() {
		return
	}
	if tt, ok := ws.tabTypes.Get(tb.typeID); ok && tt.Status != nil {
		tt.Status(c, ws.props(tb, true))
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
		if m.Item(it.Label).Checked(it.Checked).Disabled(it.Disabled).Chosen() && it.OnClick != nil {
			it.OnClick()
		}
	}
}

func banner(c *ui.Context, text string, color ui.Color) {
	t := c.Theme()
	ui.Row(c).Padding(6, 12).Gap(8).AlignItems(ui.Center).Background(t.Surface).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		ui.Icon(c, icon.TriangleAlert.SVG()).Size(14, 14).TextColor(color)
		ui.Text(c, text).FontSize(12)
	})
}

func centered(c *ui.Context, text string) {
	ui.Column(c).Grow(1).Fill().Center().Children(func() {
		ui.Text(c, text).TextColor(c.Theme().TextMuted)
	})
}
