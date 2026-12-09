package appearance

import (
	"math"

	"github.com/egoist/mygo/style"
)

// The floors a faint base_46 ink keeps against the page it is drawn on:
// WCAG 2.1's 4.5 for text below body size, and the ratios that leave a
// hairline visible and a comment legible without letting either read as
// the body. A palette is free to be quiet; a muted label, a divider or a
// line number that a reader takes for disabled text is a defect.
const (
	mutedTextContrast     = 4.5  // TextSecondary: status labels, sidebar rows, New tab
	placeholderContrast   = 4.0  // TextTertiary: placeholders, a step under TextSecondary
	hairlineContrast      = 1.5  // Border, the card's divider
	subtleHairlineRatio   = 0.6  // BorderSubtle, the divider inside the card
	subtleHairlineFloor   = 1.25 // …kept visible under its own floor
	lineNumberContrast    = 2.8  // ed.LineNumber
	indentGuideContrast   = 1.5  // ed.IndentGuide, ed.WrapGuide
	editorCommentContrast = 3.2  // ed.Tokens[TokenComment]
)

// legible returns c, or c mixed toward ink until it reaches ratio against
// bg: a palette's grey lifted out of the page its theme draws it on, its
// hue kept. A c already at the floor comes back as it is, so a theme that
// meets the floor keeps exactly its own colour.
func legible(c, ink, bg style.Color, ratio float64) style.Color {
	if contrast(c.Over(bg), bg) >= ratio {
		return c
	}
	// contrast rises with the mix toward the ink, so sixteen steps of a
	// bisection leave the smallest mix that reaches the floor.
	lo, hi := float32(0), float32(1)
	for range 16 {
		mid := (lo + hi) / 2
		if contrast(c.Mix(ink, mid).Over(bg), bg) >= ratio {
			hi = mid
		} else {
			lo = mid
		}
	}
	return c.Mix(ink, hi)
}

// contrast is WCAG 2.1's contrast ratio of two opaque colours: 1 for one
// colour with itself, 21 for black on white.
func contrast(a, b style.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// luminance is WCAG 2.1's relative luminance of c's sRGB channels.
func luminance(c style.Color) float64 {
	linear := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}
