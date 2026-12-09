package ui

import (
	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/tooltip"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	auiicon "github.com/cunninghamcard-bit/attention/native/ui/icon"
)

const tabRowHeight float32 = 34

type TabRowProps struct {
	Key        any
	Title      string
	Tooltip    string
	Icon       *ui.SVG
	IconColor  s.Color
	Selected   bool
	Muted      bool
	CloseLabel string
	OnClose    func()
}

type SplitPart struct {
	Key        any
	Title      string
	Icon       *ui.SVG
	IconColor  s.Color
	Focused    bool
	CloseLabel string
	OnClose    func()
}

type AddressBarProps struct {
	Key      any
	Prefix   string
	Name     string
	Icon     *ui.SVG
	Locked   bool
	Body     func()
	Trailing func()
	OnClick  func()
}

// TabRow draws a tab of the sidebar's list.
func TabRow(p TabRowProps) ui.Element {
	tok, k := tokens.TokensOf(), TokensOf()
	hovered := ui.NewSignal(false)
	fg := tok.Foreground
	if p.Muted && !p.Selected {
		fg = tok.TextSecondary
	}
	attrs := []s.Attr{
		s.Height(tabRowHeight + k.RowStep),
		s.AlignSelf(s.Stretch),
		s.MinWidth(0),
		s.Padding(0, 4, 0, 10),
		s.Gap(8),
		s.Align(s.Center),
		s.Radius(tok.RadiusControl),
		s.Cursor(s.CursorPointer),
		s.TextColor(fg),
	}
	if p.Selected {
		attrs = append(attrs, s.Background(k.TabRowSelected))
	} else {
		attrs = append(attrs, s.Hover(s.Background(k.TabRowHover)))
	}
	row := ui.Row().Key(p.Key).Style(attrs...).Focusable().Role(ui.RoleTab).
		Checked(p.Selected).Label(p.Title).OnHover(hovered.Set)
	if p.Selected {
		k.TabRowShadow.On(row)
	}
	if p.Tooltip != "" {
		tooltip.Tooltip(row, tooltip.TooltipProps{Text: p.Tooltip})
	}
	row.Children(func() {
		tabFace(p.Icon, p.IconColor, fg)
		ui.Text(p.Title).Style(s.FontSize(tok.TextSm), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		closeButton(p.CloseLabel, p.OnClose, 24, func() bool { return p.Selected || hovered.Get() })
	})
	return row
}

// SplitRow draws a split in the sidebar's list.
func SplitRow(key any, selected bool, parts []SplitPart) (ui.Element, []ui.Element) {
	tok, k := tokens.TokensOf(), TokensOf()
	rowAttrs := []s.Attr{
		s.Height(tabRowHeight + k.RowStep),
		s.AlignSelf(s.Stretch),
		s.MinWidth(0),
		s.Padding(3),
		s.Gap(3),
		s.Align(s.Stretch),
		s.Radius(tok.RadiusControl),
	}
	if selected {
		rowAttrs = append(rowAttrs, s.Background(k.SplitRowSelected))
	} else {
		rowAttrs = append(rowAttrs, s.Hover(s.Background(k.SplitRowHover)))
	}
	row := ui.Row().Key(key).Style(rowAttrs...).Role(ui.RoleGroup)
	out := make([]ui.Element, 0, len(parts))
	row.Children(func() {
		for _, sp := range parts {
			sp := sp
			hovered := ui.NewSignal(false)
			active := selected && sp.Focused
			partAttrs := []s.Attr{
				s.Width(0),
				s.Grow(1),
				s.MinWidth(0),
				s.Padding(0, 2, 0, 7),
				s.Gap(6),
				s.Align(s.Center),
				s.Radius(max(tok.RadiusControl-3, 0)),
				s.Cursor(s.CursorPointer),
				s.TextColor(tok.Foreground),
			}
			if active {
				partAttrs = append(partAttrs, s.Background(k.TabRowSelected))
			} else {
				partAttrs = append(partAttrs, s.Hover(s.Background(k.TabRowHover)))
			}
			part := ui.Row().Key(sp.Key).Style(partAttrs...).Focusable().Role(ui.RoleTab).
				Checked(active).Label(sp.Title).OnHover(hovered.Set)
			if active {
				k.TabRowShadow.On(part)
			}
			if sp.Title != "" {
				tooltip.Tooltip(part, tooltip.TooltipProps{Text: sp.Title})
			}
			part.Children(func() {
				tabFace(sp.Icon, sp.IconColor, tok.Foreground)
				ui.Text(sp.Title).Style(s.FontSize(tok.TextXs), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				closeButton(sp.CloseLabel, sp.OnClose, 20, func() bool { return active || hovered.Get() })
			})
			out = append(out, part)
		}
	})
	return row, out
}

// AddressBar draws the sidebar's address bar.
func AddressBar(p AddressBarProps) ui.Element {
	tok, k := tokens.TokensOf(), TokensOf()
	key := p.Key
	if key == nil {
		key = "aui.address"
	}
	barAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(tabRowHeight + k.RowStep),
		s.Padding(0, 3, 0, 10),
		s.Gap(6),
		s.Align(s.Center),
		s.Radius(tok.RadiusControl),
		s.Background(k.AddressBar),
		s.TextColor(tok.Foreground),
	}
	if p.Body == nil {
		barAttrs = append(barAttrs, s.Hover(s.Background(k.AddressBarHover)))
	}
	bar := ui.Row().Key(key).Style(barAttrs...)
	bar.Children(func() {
		if p.Body != nil {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(p.Body)
		} else {
			text := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer)).
				Role(ui.RoleButton).Label(p.Prefix + p.Name)
			if p.OnClick != nil {
				text.OnClick(p.OnClick)
			}
			text.Children(func() {
				if p.Locked {
					lock := ui.Icon(auiicon.Must("file-lock")).Style(s.Width(iconSmall), s.Height(iconSmall), s.TextColor(tok.TextSecondary), s.NoShrink(true))
					tooltip.Tooltip(lock, tooltip.TooltipProps{Text: "Read-only"})
				} else if p.Icon != nil {
					ui.Icon(p.Icon).Style(s.Width(iconSmall), s.Height(iconSmall), s.TextColor(tok.TextSecondary), s.NoShrink(true))
				}
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
					if p.Prefix != "" {
						ui.Text(p.Prefix).Style(s.FontSize(tok.TextXs), s.TextColor(tok.TextSecondary), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					}
					ui.Text(p.Name).Style(s.FontSize(tok.TextXs), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(160))
				})
			})
		}
		if p.Trailing != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(p.Trailing)
		}
	})
	return bar
}

func tabFace(glyph *ui.SVG, glyphColor, fg s.Color) {
	if glyph == nil {
		return
	}
	ink := fg
	if glyphColor.A > 0 {
		ink = glyphColor
	}
	ui.Icon(glyph).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true), s.TextColor(ink))
}

func closeButton(label string, onClose func(), size float32, shown func() bool) {
	if label == "" {
		return
	}
	x := button.Button(button.ButtonProps{
		Label:   label,
		Variant: button.ButtonGhost,
		Size:    button.ButtonSm,
		Height:  size,
		Children: func() {
			ui.Show(shown, func() {
				ui.Icon(icon.X.SVG()).Style(s.Width(12), s.Height(12))
			})
		},
	}).Style(s.Width(size), s.PaddingX(0), s.Radius(6), s.NoShrink(true))
	if onClose != nil {
		x.OnClick(onClose)
	}
}
