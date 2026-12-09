package appearance

import (
	acard "github.com/cunninghamcard-bit/acard-ui/tokens"
	"github.com/egoist/mygo/ui"

	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

// Borders draws a subtree with ACard's Border and BorderStrong in the app's
// border colors, for components whose lines are what they show (a track, a
// frame) where acardOf clears the borders it draws around controls. Its
// zero value is ready. It registers a theme of its own, so a view keeps one
// for as long as it draws.
type Borders struct {
	ui     ui.Theme
	tokens aui.Tokens
	acard  acard.Tokens
}

// View builds children under the theme c draws with, but for those borders.
func (b *Borders) View(children func()) {
	c := ui.Current()
	src := c.Theme()
	b.ui, b.tokens, b.acard = *src, *aui.TokensFor(src), *acard.TokensOf()
	b.acard.Border, b.acard.BorderStrong = b.tokens.Border, b.tokens.BorderStrong
	aui.Register(&b.ui, &b.tokens)
	acard.Register(&b.ui, &b.acard)
	c.SetTheme(&b.ui)
	children()
	c.SetTheme(src)
}
