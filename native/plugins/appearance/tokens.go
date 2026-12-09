package appearance

import (
	s "github.com/egoist/mygo/style"

	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

// tokens are t's interface colors by role (RFC 0004 §3): attention#11's
// table over base_30, every other role an alias or an alpha of one of its
// colors, and d's row step.
func tokens(t Theme, d density) *aui.Tokens {
	text, accent, red := t.color("white"), t.color("blue"), t.color("red")
	page := t.color("black")
	secondary, border := t.color("grey_fg2"), text.Alpha(0.125)
	tertiary := t.color("grey_fg")
	if t.Dark {
		// A dark palette's inks sit a step under their floor: its 60% white
		// labels and its grey_fg placeholders (the hotkeys' "Record
		// shortcut", a search field's) read as disabled text. Lifted to the
		// same floors the light side keeps, the placeholders stay a step
		// under the labels and both stay readable.
		secondary = legible(text.Alpha(0.6), text, page, mutedTextContrast)
		border = t.color("grey")
		tertiary = legible(tertiary, text, page, placeholderContrast)
	} else {
		// A light palette keeps its greys a few steps from its page: grey_fg2
		// and a 12.5% ink read as disabled text and as no divider at all.
		// Both are lifted to their floor, hue and translucency kept.
		secondary = legible(secondary, text, page, mutedTextContrast)
		border = legible(border, text, page, hairlineContrast)
	}
	subtle := border.Alpha(subtleHairlineRatio)
	if !t.Dark {
		subtle = legible(subtle, text, page, subtleHairlineFloor)
	}
	muted := t.pick("darker_black", "one_bg3")
	black := s.RGBA(0, 0, 0, 1)
	// TODO(mygo 1.0): .Alpha is not in 1.0: see docs/ui/migration.md
	k := &aui.Tokens{
		BgWindow: t.pick("black", "darker_black"), BgPage: t.color("black"), BgRaised: t.pick("black", "one_bg"),
		BgOverlay: t.pick("black", "black2"), BgField: t.pick("darker_black", "one_bg2"), BgInverse: text,
		Text: text, TextSecondary: secondary, TextTertiary: tertiary,
		TextOnAccent: t.color("black"), TextInverse: t.color("black"), TextLink: accent,
		BorderSubtle: subtle, Border: border, BorderStrong: border, BorderFocus: accent.Alpha(0.25),
		FillHover: muted.Alpha(0.5), FillPressed: muted, FillSelected: accent.Alpha(0.1), FillAccent: accent.Alpha(0.1),
		AccentFill: accent, AccentFillHover: accent.Alpha(0.9), AccentFillPressed: accent.Alpha(0.8),
		AccentBorder: accent.Alpha(0.55),
		Error:        red, Warning: t.color("yellow"), Success: t.color("green"), Info: accent, ErrorFill: red,
		Selection: accent.Alpha(0.25), Highlight: t.color("yellow").Alpha(0.4), Scrollbar: text.Alpha(0.25),
		Scrim:        black.Alpha(0.32),
		ShadowSmall:  aui.Shadow{Y: 1, Blur: 2, Color: black.Alpha(0.08)},
		ShadowMedium: aui.Shadow{Y: 12, Blur: 32, Color: black.Alpha(0.18)},
		ShadowLarge:  aui.Shadow{Y: 24, Blur: 64, Color: black.Alpha(0.28)},
	}
	aui.ComponentTokens(k)
	k.TabRowSelected = t.pick("black2", "one_bg")
	k.RowStep = d.step
	return k
}
