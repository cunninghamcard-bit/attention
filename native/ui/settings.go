package ui

import (
	"github.com/cunninghamcard-bit/acard-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SettingsSection is a settings group: a caption, then body's rows in one
// raised card, divided (omgui's PreferenceSection).
func SettingsSection(title string, body func()) ui.Element {
	tok := tokens.TokensOf()
	col := ui.Column().Style(s.Width(s.Fill), s.Gap(8))
	col.Children(func() {
		if title != "" {
			SectionLabel(title).Style(s.Padding(0, 8, 0, 8))
		}
		// TODO(mygo 1.0): .Radius(tok.RadiusPanel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(TokensOf().BgRaised) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		shadow(ui.Column().Style(s.Width(s.Fill), s.Padding(0, 16, 0, 16), s.Radius(tok.RadiusPanel), s.Background(TokensOf().BgRaised)), tok.ShadowResting).
			Dividers(s.Rule{Width: 1, Color: tok.BorderSubtle}).Children(body)
	})
	return col
}

// PreferenceRow is one settings row: label and description at the start,
// trailing at the end.
func PreferenceRow(label, description string, trailing func()) ui.Element {
	tok := tokens.TokensOf()
	row := ui.Row().Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(12, 0, 12, 0), s.Gap(16), s.Align(s.Center))
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			// TODO(mygo 1.0): .FontSize(tok.TextSm) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(tok.TextSm), s.FontWeight(500), s.Width(s.Fill))
			if description != "" {
				// TODO(mygo 1.0): .FontSize(tok.TextXs) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(tok.TextSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(description).Style(s.FontSize(tok.TextXs), s.TextColor(tok.TextSecondary), s.Width(s.Fill))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if trailing != nil {
			ui.Column().Style(s.NoShrink(true), s.Align(s.End)).Children(trailing)
		}
	})
	return row
}
