// Package palette is the palette UI plugin (RFC 0001 §6 palette-ui).
package palette

import (
	"context"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/input"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

// ID is the plugin's name and its overlay's.
const ID = "palette"

// Plugin draws the palette while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"slots"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var sl *slots.Registry
		if err := rctx.Use("slots", &sl); err != nil {
			return err
		}
		_, off := Register(sl)
		rctx.Effect(func(context.Context) error { off(); return nil })
		return nil
	},
})

// Palette is the modal's state, on the main thread only.
type Palette struct {
	slots    *slots.Registry
	open     string
	query    string
	ranked   string
	gen      int
	items    []slots.PaletteItem
	selected int
}

// Register draws the palette until off is called.
func Register(sl *slots.Registry) (p *Palette, off func()) {
	p = &Palette{slots: sl}
	return p, sl.RegisterOverlay(slots.Overlay{ID: ID, Order: 0, View: p.View})
}

// Open reports the shown source's ID, "" while closed.
func (p *Palette) Open() string { return p.open }

// Items are the rows shown.
func (p *Palette) Items() []slots.PaletteItem { return p.items }

// View draws the palette while it is open.
func (p *Palette) View() {
	if id, query := p.slots.TakePaletteRequest(); id != "" {
		p.show(id, query)
	}
	if p.open == "" {
		return
	}
	src := p.slots.LookupPaletteSource(p.open)
	if src == nil {
		p.close()
		return
	}

	querySig := ui.NewSignal(p.query)
	selSig := ui.NewSignal(p.selected)
	p.rerank(*src)

	ui.Effect(func() {
		q := querySig.Get()
		if q != p.query {
			p.query = q
			p.rerank(*src)
			selSig.Set(p.selected)
		}
	})

	layer := ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Background(aui.TokensOf().Scrim)).
		OnClick(func() { p.close() }).
		OnShortcut(0, ui.KeyEscape, func() { p.close() }).
		OnShortcut(0, ui.KeyDown, func() {
			if p.selected+1 < len(p.items) {
				p.selected++
				selSig.Set(p.selected)
			}
		}).
		OnShortcut(0, ui.KeyUp, func() {
			if p.selected > 0 {
				p.selected--
				selSig.Set(p.selected)
			}
		}).
		OnShortcut(ui.Cmd, ui.KeyEnter, func() { p.accept(*src, true) })

	layer.Children(func() {
		panel := ui.Column().Key("palette").Style(s.Margin(72, 0, 72, 0), s.Width(640), s.MaxHeight(460), s.Overflow(s.Clip))
		aui.Frost(panel, 12)
		panel.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					field := input.Input(querySig, input.InputProps{Placeholder: src.Placeholder})
					field.Label(src.Placeholder).AutoFocus()
					field.OnSubmit(func() { p.accept(*src, false) })
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Padding(6)).Children(func() {
				ui.Dynamic(func() {
					_ = querySig.Get()
					_ = selSig.Get()
					p.rows(*src)
				})
			})
			if src.Footer != nil {
				ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.BorderColor(s.Palette.Border), s.BorderWidth(1, 0, 0, 0)).Children(func() {
					ui.Dynamic(func() {
						src.Footer(querySig.Get())
					})
				})
			}
		})
	})
}

func (p *Palette) close() { p.open = "" }

func (p *Palette) show(id, query string) {
	if p.open == id && query == "" {
		p.close()
		return
	}
	src := p.slots.LookupPaletteSource(id)
	if src == nil {
		return
	}
	p.open, p.query, p.ranked, p.selected, p.items = id, query, "\x00", 0, nil
	if src.Open != nil {
		src.Open()
	}
}

func (p *Palette) rerank(src slots.PaletteSource) {
	gen := 0
	if src.Generation != nil {
		gen = src.Generation()
	}
	if p.ranked == p.query && p.gen == gen {
		return
	}
	if p.ranked != p.query {
		p.selected = 0
	}
	p.ranked, p.gen = p.query, gen
	p.items = nil
	if src.Items != nil {
		p.items = src.Items(p.query)
	}
	p.selected = min(p.selected, max(0, len(p.items)-1))
}

func (p *Palette) accept(src slots.PaletteSource, newTab bool) {
	if p.selected < len(p.items) {
		it := p.items[p.selected]
		p.close()
		if it.Choose != nil {
			it.Choose(newTab)
		}
		return
	}
	if src.Submit != nil && src.Submit(p.query) {
		p.close()
	}
}

func (p *Palette) rows(src slots.PaletteSource) {
	if len(p.items) == 0 {
		if src.Empty != nil {
			if msg := src.Empty(p.query); msg != "" {
				ui.Text(msg).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12), s.Padding(6, 8))
			}
		}
		return
	}
	ui.ScrollView().Style(s.MaxHeight(380), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for i, it := range p.items {
				idx := i
				hint := it.Hint
				props := aui.CommandRowProps{
					Key: it.Key, Label: it.Label, Detail: it.Detail, Icon: it.Icon, Selected: idx == p.selected,
					OnClick: func() { p.selected = idx; p.accept(src, false) },
				}
				if hint != "" {
					props.Trailing = func() { ui.Text(hint).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted)) }
				}
				aui.CommandRow(props)
			}
		})
	})
}
