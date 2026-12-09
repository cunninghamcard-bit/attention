package ui

import (
	"cmp"
	"time"

	"github.com/cunninghamcard-bit/acard-ui/tokens"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	controlHeight float32 = 32
	itemHeight    float32 = 30
	iconSmall     float32 = 14
	iconSize      float32 = 16
	labelSize     float32 = 13
	smallSize     float32 = 12
	captionSize   float32 = 11
)

// Face returns the color to apply to an element.
func Face(_ ui.Element, _ any, to style.Color) style.Color {
	return to
}

// Arrive eases e from a pose to rest on mount.
func Arrive(e ui.Element, from style.Transform, delay time.Duration) ui.Element {
	if reduced() {
		return e
	}
	p := ui.Keyframes([]ui.Keyframe{{Value: 1}, {At: 160 * time.Millisecond, Value: 0, Ease: ui.EaseOut}},
		ui.KeyframeOptions{Delay: delay})
	s := cmp.Or(from.Scale, 1)
	return e.Style(
		style.X(func() float32 { return from.X * p.Get() }),
		style.Y(func() float32 { return from.Y * p.Get() }),
		style.Scale(func() float32 { return 1 + (s-1)*p.Get() }),
		style.Opacity(func() float32 { return 1 - p.Get() }),
	)
}

// Card styles el as a content card.
func Card(el ui.Element) ui.Element {
	c := ui.Current()
	t, k := c.Theme(), TokensOf()
	el.Style(style.Radius(t.Radius), style.Overflow(style.Clip), style.Background(k.BgPage))
	k.CardShadow.On(el)
	if t.Dark {
		el.Style(style.BorderWidth(1), style.BorderColor(k.CardBorder))
	}
	return el
}

func reduced() bool { c := ui.Current(); return c.Preferences().ReduceMotion }

// EmptyPane draws a centered muted placeholder line.
func EmptyPane(text string) {
	tok := tokens.TokensOf()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(text).Style(style.FontSize(tok.TextSm), style.TextColor(tok.TextSecondary))
	})
}

func controlRadius(t *ui.Theme) float32 { return max(t.Radius-2, 0) }

// ring is the edge of a focused field.
func ring(e ui.Element, k *Tokens, focused bool) ui.Element {
	if focused {
		return e.Style(style.BorderWidth(2), style.BorderColor(k.BorderFocus))
	}
	return e.Style(style.BorderWidth(0))
}

func shadow(el ui.Element, shadows []tokens.Shadow) ui.Element {
	if len(shadows) == 0 {
		return el
	}
	bs := make([]style.BoxShadow, len(shadows))
	for i, s := range shadows {
		bs[i] = style.BoxShadow{X: s.X, Y: s.Y, Blur: s.Blur, Spread: s.Spread, Color: s.Color}
	}
	return el.Style(style.Shadow(bs[0], bs[1:]...))
}
