package ui

import (
	"cmp"

	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	sideRowHeight float32 = 28
	indentStep    float32 = 16
)

type SideRowProps struct {
	Key      any
	Selected bool
	Depth    int
	Height   float32
	Guides   bool
}

type SidebarItemProps struct {
	Key      any
	Label    string
	Icon     *ui.SVG
	Selected bool
}

type CommandRowProps struct {
	Key      any
	Label    string
	Detail   string
	Icon     *ui.SVG
	Selected bool
	Trailing func()
	OnClick  func()
}

// SideRow draws a borderless pill row.
func SideRow(p SideRowProps) ui.Element {
	tok, k := tokens.TokensOf(), TokensOf()
	depth := max(p.Depth, 0)
	attrs := []s.Attr{
		s.Height(cmp.Or(p.Height, sideRowHeight) + k.RowStep),
		s.AlignSelf(s.Stretch),
		s.MinWidth(0),
		s.Padding(0, 8, 0, 8+float32(depth)*indentStep),
		s.Gap(6),
		s.Align(s.Center),
		s.Radius(tok.RadiusControl),
		s.Cursor(s.CursorPointer),
		s.FontSize(tok.TextSm),
	}
	if p.Selected {
		attrs = append(attrs, s.TextColor(tok.Foreground), s.Background(k.TabRowSelected))
	} else {
		attrs = append(attrs,
			s.TextColor(tok.TextSecondary),
			s.Hover(s.TextColor(tok.Foreground), s.Background(k.TabRowHover)),
		)
	}
	row := ui.Row().Key(p.Key).Style(attrs...).Focusable().Role(ui.RoleButton).Checked(p.Selected)
	if p.Selected {
		k.TabRowShadow.On(row)
	}
	if p.Guides && depth > 0 {
		line := tok.BorderSubtle
		row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			for d := range depth {
				painter.Fill(ui.Rect{X: r.X + 15 + float32(d)*indentStep, Y: r.Y, W: 1, H: r.H}, line, 0)
			}
		})
	}
	return row
}

// Disclosure is the chevron of a row that expands.
func Disclosure(open bool, size float32) ui.Element {
	turn := float32(0)
	if open {
		turn = 90
	}
	return ui.Icon(icon.ChevronRight.SVG()).Style(
		s.Width(size),
		s.Height(size),
		s.TextColor(s.Palette.TextMuted),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		s.Rotate(turn),
	)
}

// SidebarItem draws a navigation row.
func SidebarItem(p SidebarItemProps) ui.Element {
	tok, k := tokens.TokensOf(), TokensOf()
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(tok.ControlHeightMd),
		s.Padding(0, 10, 0, 10),
		s.Gap(8),
		s.Radius(tok.RadiusControl),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Cursor(s.CursorPointer),
	}
	weight := s.Weight(400)
	if p.Selected {
		weight = 500
		attrs = append(attrs, s.TextColor(tok.Foreground), s.Background(k.TabRowSelected))
	} else {
		attrs = append(attrs,
			s.TextColor(tok.TextSecondary),
			s.Hover(s.TextColor(tok.Foreground), s.Background(k.TabRowHover)),
		)
	}
	b := ui.ButtonBase().Label(p.Label).Checked(p.Selected).Style(attrs...)
	if p.Key != nil {
		b.Key(p.Key)
	}
	if p.Selected {
		k.TabRowShadow.On(b)
	}
	b.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true))
		}
		ui.Text(p.Label).Style(s.FontSize(tok.TextSm), s.FontWeight(weight), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
	})
	return b
}

// CommandRow draws a single-line palette row.
func CommandRow(p CommandRowProps) ui.Element {
	c := ui.Current()
	tok := tokens.TokensOf()
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(tok.ControlHeightLg),
		s.Padding(0, 10, 0, 10),
		s.Radius(c.Theme().Radius),
		s.Gap(10),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.TextColor(tok.Foreground),
	}
	if p.Selected {
		attrs = append(attrs, s.Background(tok.AccentSubtle))
	} else {
		attrs = append(attrs, s.Hover(s.Background(tok.SurfaceMuted)))
	}
	b := ui.ButtonBase().Key(p.Key).Label(p.Label).Style(attrs...)
	if p.OnClick != nil {
		b.OnClick(p.OnClick)
	}
	b.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true), s.TextColor(tok.TextSecondary))
		}
		ui.Text(p.Label).Style(s.FontSize(tok.TextBase), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		if p.Detail != "" {
			ui.Text(p.Detail).Style(s.FontSize(tok.TextXs), s.TextColor(tok.TextSecondary), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(2), s.MinWidth(0))
		}
		ui.Box().Style(s.Grow(1))
		if p.Trailing != nil {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(p.Trailing)
		}
	})
	return b
}

// SectionLabel is a group caption: small, medium weight, muted.
func SectionLabel(text string) ui.Element {
	return ui.Text(text).Style(s.FontSize(captionSize), s.FontWeight(500), s.TextColor(tokens.TokensOf().TextSecondary), s.SingleLine(true))
}
