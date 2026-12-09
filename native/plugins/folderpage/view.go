package folderpage

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cunninghamcard-bit/acard-ui/components/breadcrumb"
	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/card"
	"github.com/cunninghamcard-bit/acard-ui/components/emptystate"
	"github.com/cunninghamcard-bit/acard-ui/components/segmentedcontrol"
	"github.com/cunninghamcard-bit/acard-ui/components/sortabledatatable"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cunninghamcard-bit/attention/native/internal/fileicon"
	"github.com/cunninghamcard-bit/attention/native/internal/textdoc"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

const (
	// cardMinWidth is the narrowest a card gets before the grid drops a
	// column.
	cardMinWidth float32 = 220
	// A card's media and the sheets of paper in it (Project.dc.html .media,
	// .sheet): the sheets run past the media, which cuts them.
	mediaHeight float32 = 150
	sheetInset  float32 = 20
	sheetHeight float32 = 180
	sheetRadius float32 = 12
	sheetPadX   float32 = 14
	sheetPadY   float32 = 12
	// previewScale draws a file's start on its sheet at half its size.
	previewScale float32 = 0.5
	// cardChrome is the card's border and the grid cell's around it.
	cardChrome float32 = 8
	// descriptionCh is how many "0"s wide a card's description is at most
	// (card.go's cardDescriptionCh).
	descriptionCh float32 = 34
	maxFits               = 1024
	// blank keeps a card's description line while it has none yet.
	blank = " "
)

// fitKey is a text fitted to a width at a size.
type fitKey struct {
	text           string
	size, track, w float32
	weight         int
}

// body is the page: the bar, then the cards or the list. Per frame it sorts
// nothing (the order is kept until the listing or the sort changes) and
// builds the visible cards only, each looking through at most maxQueued
// waiting previews while its own is unread.
func (ps *Pages) body(p tabtypes.Props) {
	c := ui.Current()
	ps.sync()
	defer ps.save()
	pg := ps.pageOf(p)
	if ps.app != nil {
		ps.md.Theme = ps.app.Markdown(c.Theme().Dark)
	}
	switch {
	case p.Info.Missing || pg.gone:
		textdoc.Centered("This folder does not exist.")
		return
	case pg.err != "":
		textdoc.Centered(pg.err)
		return
	case !pg.listed:
		textdoc.Centered("Loading…")
		return
	}
	ui.Column().Key(fmt.Sprintf("folder-%d", p.Info.ID)).Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		ps.bar(pg)
		switch {
		case len(pg.entries) == 0:
			emptystate.EmptyState(emptystate.EmptyStateProps{Title: "This folder is empty"})
		case ps.view == viewList:
			ps.listView(pg)
		default:
			ps.cardsView(pg, p.Info.Focused)
		}
	})
}

// bar is the page's head (Project.dc.html .top, .info): the folder's path,
// then the sort and the view.
func (ps *Pages) bar(pg *page) {
	tok := tokens.TokensOf()
	// TODO(mygo 1.0): .Gap(tok.Space3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(tok.Space4) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Align(style.Center), style.Gap(tok.Space3), style.Padding(tok.Space4, tok.Space4, tok.Space2, tok.Space6)).Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			ps.borders.View(func() {
				breadcrumb.Breadcrumb(breadcrumb.BreadcrumbProps{Items: ps.crumbs(pg), Label: "Folder path"})
			})
		})
		ps.sortButton()
		segmentedcontrol.SegmentedControl(&ps.view, segmentedcontrol.SegmentedControlProps{Label: "View",
			Options: []segmentedcontrol.SegmentedControlSegment{{Value: viewCards, Label: "Cards"}, {Value: viewList, Label: "List"}}})
	})
}

// crumbs are pg's folder's path: from its project's root, or, outside every
// project, from the folder first opened (RFC 0006 §6.5).
func (ps *Pages) crumbs(pg *page) []breadcrumb.BreadcrumbItem {
	root, label := pg.dir, filepath.Base(pg.dir)
	if m, ok := ps.nav.Project(pg.dir); ok {
		root, label = m.Path, m.Name
	} else if r, ok := ps.roots[pg.dir]; ok {
		root, label = r, filepath.Base(r)
	}
	items := []breadcrumb.BreadcrumbItem{ps.crumb(pg, label, root)}
	if rel, err := filepath.Rel(root, pg.dir); err == nil && rel != "." {
		at := root
		for _, seg := range strings.Split(rel, string(filepath.Separator)) {
			at = filepath.Join(at, seg)
			items = append(items, ps.crumb(pg, seg, at))
		}
	}
	return items
}

func (ps *Pages) crumb(pg *page, label, dir string) breadcrumb.BreadcrumbItem {
	return breadcrumb.BreadcrumbItem{Label: label, OnClick: func() { ps.enter(pg.dir, dir) }}
}

// sortButton switches the sort between the names and the newest first.
func (ps *Pages) sortButton() {
	label, glyph := "Name", icon.ArrowUpNarrowWide
	switch ps.sort.Key {
	case keyModified:
		label = "Last modified"
	case keySize:
		label = "Size"
	}
	if ps.sort.Direction == sortabledatatable.SortDescending {
		glyph = icon.ArrowDownWideNarrow
	}
	b := button.Button(button.ButtonProps{Variant: button.ButtonGhost, Size: button.ButtonSm, LabelKey: label,
		Children: func() {
			ui.Icon(glyph.SVG()).Size(14, 14)
			ui.Text(label)
		}})
	if b.Clicked() {
		next := sortabledatatable.SortState{Key: keyModified, Direction: sortabledatatable.SortDescending}
		if ps.sort.Key == keyModified {
			next = sortabledatatable.SortState{Key: keyName, Direction: sortabledatatable.SortAscending}
		}
		ps.sort = next
	}
}

// cardsView is the cards in a grid as many columns wide as fit, built as
// they show; the arrows choose a card and Enter opens it, as a click does.
func (ps *Pages) cardsView(pg *page, focused bool) {
	c := ui.Current()
	tok := tokens.TokensOf()
	shown := pg.cards(ps.sort)
	ps.pv.begin(c.Now())
	pg.grid.Key = func(i int) any { return shown[i].Path }
	pg.grid.Label = func(i int) string { return shown[i].Name }
	pg.grid.Selected = &pg.chosen
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	ch, _ := c.MeasureText(0, ui.Span{Text: "0", Style: style.Of(style.Font(tok.FontBody), style.FontSize(tok.TextSm))})
	// TODO(mygo 1.0): ui.GridView takes the items and a key in 1.0, not a *GridState: ui.GridView(items, key, func(it T, r ui.ListRow) { … }).CellSize(minWidth, height)
	grid := ui.GridView(&pg.grid, len(shown), cardMinWidth, cardHeight(tok), func(i int) { ps.card(pg, shown[i], ch*descriptionCh) })
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
	grid.Grow(1).MinHeight(0).Padding(tok.Space2, tok.Space6, tok.Space6, tok.Space6)
	if focused {
		grid.AutoFocus()
	}
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if grid.Submitted() && pg.chosen >= 0 && pg.chosen < len(shown) {
		ps.openEntry(pg, shown[pg.chosen])
	}
}

// card is an entry's card (Project.dc.html .ac): its preview, its name,
// its summary, its kind and when it changed. A click opens it.
func (ps *Pages) card(pg *page, e fsplugin.Entry, describeW float32) {
	c := ui.Current()
	tok := tokens.TokensOf()
	pv := ps.pv.get(e)
	hit := ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Cursor(style.CursorPointer))
	inner := hit.Bounds().W - 2*tok.Space5 - 2
	hit.Children(func() {
		card.Card(nil, card.CardProps{
			Title: ps.fit(ui.Span{Text: e.Name, Style: style.Of(style.Font(tok.FontBody), style.FontSize(tok.TextLg), style.FontWeight(500),
				style.LetterSpacing(tok.TextLg*tok.TrackingBody))}, inner),
			Description: ps.fit(ui.Span{Text: describe(e, pv), Style: style.Of(style.Font(tok.FontBody), style.FontSize(tok.TextSm))}, min(inner, describeW)),
			Media:       func() { ps.media(tok, e, pv) },
			Avatar: func() {
				// TODO(mygo 1.0): .Width(tok.Space8) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Height(tok.Space8) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(style.Width(tok.Space8), style.Height(tok.Space8), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ps.glyph(tok, e, 16) })
			},
			Meta:   func() { ui.Text(typeName(e)) },
			Status: "Edited " + ago(e.ModTime, c.Now()),
		}).Grow(1)
	})
	hit.OnClick(func() {
		ps.openEntry(pg, e)
	})
}

// media is a card's preview: a folder's sheets, an image, a file's start
// drawn as it reads and shrunk onto a sheet, else the file's icon.
func (ps *Pages) media(tok *tokens.Tokens, e fsplugin.Entry, pv *preview) {
	ui.Box().Style(style.Width(style.Percent(100)), style.Height(mediaHeight)).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case e.Dir:
			folderSheets(tok, pv)
		case pv != nil && pv.img != nil:
			ui.Image(pv.img).Fit(ui.Cover).Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)))
		case pv != nil && pv.text != "":
			s := sheet(tok, sheetInset, sheetInset, sheetInset)
			shrunk(s, cardMinWidth-2*sheetInset, func() { markdown.View(pv.text, &ps.md) })
		default:
			ui.Column().Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ps.glyph(tok, e, 40) })
		}
	})
}

// glyph is an entry's icon: a folder's, or a file's from the file icon
// theme.
func (ps *Pages) glyph(tok *tokens.Tokens, e fsplugin.Entry, size float32) {
	c := ui.Current()
	if e.Dir {
		// TODO(mygo 1.0): .TextColor(tok.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon.Folder.SVG()).Size(size, size).Style(style.TextColor(tok.TextSecondary))
		return
	}
	var icons fileicon.Theme
	if ps.app != nil {
		icons = ps.app.Icons()
	}
	// TODO(mygo 1.0): .TextColor(icons.Color(e.Name, c.Theme().Dark)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Icon(icons.For(e.Name)).Size(size, size).Style(style.TextColor(icons.Color(e.Name, c.Theme().Dark)))
}

// listView is the entries as a table of their names, modification times
// and sizes, which sorts by a click on a column's head. ACard's table builds
// every row.
func (ps *Pages) listView(pg *page) {
	tok := tokens.TokensOf()
	ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		// TODO(mygo 1.0): .Padding(tok.Space2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Padding(tok.Space2, tok.Space6, tok.Space6, tok.Space6)).Children(func() {
			sortabledatatable.SortableDataTable(&ps.sort, nil, sortabledatatable.SortableDataTableProps{
				Rows:    pg.tableRows(),
				Columns: ps.columns(tok, pg),
				RowKey: func(row sortabledatatable.SortableDataTableRow) string {
					e, _ := row[keyEntry].(fsplugin.Entry)
					return e.Path
				},
				Caption: "Folder contents",
			})
		})
	})
}

// columns are the list's: the name opens the entry as its card does.
func (ps *Pages) columns(tok *tokens.Tokens, pg *page) []sortabledatatable.DataColumn {
	c := ui.Current()
	no, yes := false, true
	text := func(s string) ui.Element {
		// TODO(mygo 1.0): .FontSize(tok.TextSm) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(tok.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		return ui.Text(s).Style(style.FontSize(tok.TextSm), style.TextColor(tok.TextSecondary), style.NoWrap(true))
	}
	return []sortabledatatable.DataColumn{
		{Key: keyName, Label: "Name", Numeric: &no, Render: func(_ any, row sortabledatatable.SortableDataTableRow) {
			e, _ := row[keyEntry].(fsplugin.Entry)
			// TODO(mygo 1.0): .Gap(tok.Space2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			name := ui.Row().Style(style.Align(style.Center), style.Gap(tok.Space2), style.MinWidth(0), style.Cursor(style.CursorPointer))
			name.Children(func() {
				ps.glyph(tok, e, 16)
				// TODO(mygo 1.0): .FontSize(tok.TextSm) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(e.Name).Style(style.FontSize(tok.TextSm), style.MaxLines(1), style.MinWidth(0))
			})
			name.OnClick(func() {
				ps.openEntry(pg, e)
			})
		}},
		{Key: keyModified, Label: "Modified", Numeric: &no, Width: 180, Render: func(v any, _ sortabledatatable.SortableDataTableRow) {
			t, _ := v.(time.Time)
			text(ago(t.UnixNano(), c.Now()))
		}},
		{Key: keySize, Label: "Size", Numeric: &yes, Width: 120, Render: func(v any, _ sortabledatatable.SortableDataTableRow) {
			size := "—"
			if n, ok := v.(int64); ok {
				size = textdoc.Size(n)
			}
			text(size).FillWidth().TextAlign(style.End).FontFeatures("tnum")
		}},
	}
}

// fit is span's text cut with an ellipsis to w DIPs: a card's title and
// description wrap, and a grid's rows are all one height.
func (ps *Pages) fit(span ui.Span, w float32) string {
	c := ui.Current()
	if w <= 0 || span.Text == "" {
		return span.Text
	}
	k := fitKey{text: span.Text, size: span.Size, track: span.LetterSpacing, w: w, weight: span.Weight}
	if f, ok := ps.fits[k]; ok {
		return f
	}
	if len(ps.fits) > maxFits {
		clear(ps.fits)
	}
	f := span.Text
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	if tw, _ := c.MeasureText(0, span); tw > w {
		r := []rune(span.Text)
		lo, hi := 0, len(r)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			span.Text = string(r[:mid]) + "…"
			if tw, _ := c.MeasureText(0, span); tw <= w {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		f = string(r[:lo]) + "…"
	}
	ps.fits[k] = f
	return f
}

// cardHeight is a card's: its media, then its content (card.go's
// cardContent) with one line of title and of description, and a footer as
// tall as its avatar or its two lines of byline.
func cardHeight(tok *tokens.Tokens) float32 {
	footer := max(tok.Space8, 2*tok.TextXs*tok.LeadingBody)
	content := 2*tok.Space5 + tok.TextLg*1.3 + tok.Space2 + tok.TextSm*tok.LeadingBody + tok.Space5 + footer
	return mediaHeight + content + cardChrome
}

// sheet is a sheet of paper in a card's media, inset from its left, right
// and top.
func sheet(tok *tokens.Tokens, left, right, top float32) ui.Element {
	// TODO(mygo 1.0): .Background(tok.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	s := ui.Column().Style(style.Position(style.Absolute), style.Left(left), style.Right(right), style.Top(top), style.Height(sheetHeight), style.Radius(sheetRadius), style.Background(tok.Surface), style.Overflow(style.Clip))
	for _, sh := range tok.ShadowResting {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(…) in the element's Style, given a signal or a function of the state
		s = s.Shadow(sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color)
	}
	return s
}

// folderSheets are a folder's card: three sheets stacked askew, the front
// one listing its first entries (Project.dc.html .sheet.f1–f3).
func folderSheets(tok *tokens.Tokens, pv *preview) {
	// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
	sheet(tok, 26, 34, 18).Rotate(-3.5)
	sheet(tok, 34, 24, 22).Rotate(3)
	front := sheet(tok, 28, 28, 30)
	if pv == nil {
		return
	}
	shrunk(front, cardMinWidth-56, func() {
		// TODO(mygo 1.0): .Gap(tok.Space2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Gap(tok.Space2)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, name := range pv.names {
				// TODO(mygo 1.0): .FontSize(tok.TextBase) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(tok.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(name).Style(style.FontSize(tok.TextBase), style.TextColor(tok.TextSecondary), style.MaxLines(1))
			}
		})
	})
}

// shrunk builds content on sheet s at 1/previewScale its width and draws it
// at previewScale: what the reader shows, smaller (Quiet.md draws its
// thumbnails so). It takes no input. guess is s's width until it has one.
func shrunk(s ui.Element, guess float32, content func()) {
	w := s.Bounds().W
	if w <= 0 {
		w = guess
	}
	s.Children(func() {
		// TODO(mygo 1.0): .Width(w / previewScale) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
		// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(w/previewScale), style.Padding(sheetPadY/previewScale, sheetPadX/previewScale)).
			TransformOrigin(0, 0).Scale(previewScale, previewScale).IgnoreInput(true).Cache().Children(content)
	})
}

// describe is the line under a card's name: a folder's count, a file's
// summary.
func describe(e fsplugin.Entry, pv *preview) string {
	switch {
	case pv == nil:
		return blank
	case e.Dir:
		return items(pv.count)
	case pv.summary != "":
		return pv.summary
	}
	return blank
}

// typeName is what kind of entry e is, under its card's name.
func typeName(e fsplugin.Entry) string {
	ext := strings.ToLower(filepath.Ext(e.Name))
	switch {
	case e.Dir:
		return "Folder"
	case bitmapExts[ext]:
		return "Image"
	case ext == ".svg":
		return "SVG image"
	}
	if l := editor.LanguageFor(e.Name); l != nil {
		return l.Name
	}
	if ext != "" {
		return strings.ToUpper(ext[1:]) + " file"
	}
	return "File"
}

func items(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

// ago is when mod (Unix nanoseconds) was, as people say it.
func ago(mod int64, now time.Time) string {
	t := time.Unix(0, mod)
	d := now.Sub(t)
	switch {
	case mod == 0:
		return "—"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return count(int(d/time.Minute), "minute") + " ago"
	case d < 24*time.Hour:
		return count(int(d/time.Hour), "hour") + " ago"
	case d < 48*time.Hour:
		return "yesterday"
	case d < 7*24*time.Hour:
		return count(int(d/(24*time.Hour)), "day") + " ago"
	case d < 14*24*time.Hour:
		return "last week"
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
