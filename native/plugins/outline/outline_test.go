package outline

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cunninghamcard-bit/acard-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	indexplugin "github.com/cunninghamcard-bit/attention/native/plugins/index"
	"github.com/cunninghamcard-bit/attention/native/plugins/markdownui"
	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

func TestTocDrawsItsLineWithoutAnotherEvent(t *testing.T) {
	app := appearance.New(settings.New(nil, slots.New(nil)), t.TempDir(), func(f func()) { f() })
	app.IsDark = func() bool { return false }
	text := "# Title\n\n" + strings.Repeat("Some words to read.\n\n", 4) + "## One\n\nBody.\n\n## Two\n\nBody.\n"
	fs := fsplugin.FS{Read: func(context.Context, string, int64) (fsplugin.File, error) { return fsplugin.File{Text: text}, nil }}
	posts := make(chan func(), 4)
	post := func(f func()) { posts <- f }
	types := tabtypes.New(func() {})
	v, off := markdownui.Register(t.Context(), fs, shell.New(), actions.New(), types, nil, app, post)
	t.Cleanup(off)
	typ, _ := types.Get(markdownui.ID)
	info := tabtypes.Info{ID: 1, Kind: markdownui.Kind, Path: "/n/a.md", Version: 1}
	idx := indexplugin.Index{Headings: func(context.Context, string) ([]indexplugin.Heading, error) { return nil, nil }}
	p := &Pane{ctx: t.Context(), post: post, ws: activeTab{info}, idx: idx, reading: v.Reading}
	var accent s.Color
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(app.UI())
		accent = tokens.TokensOf().Accent
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() { typ.Body(tabtypes.Props{Info: info}) })
			ui.Column().Style(s.Width(280), s.NoShrink(true)).Children(func() { p.view(slots.PanelProps{}) })
		})
	}, 900, 600)
	tt.Frame()
	(<-posts)()
	(<-posts)()
	tt.Frame()
	tt.Advance(2 * time.Second)
	if tt.FramePending() {
		t.Fatal("the outline keeps asking for frames")
	}
	list, ok := tt.AccessByRole(ui.RoleList, "")
	if !ok {
		t.Fatal("the outline shows no table of contents")
	}
	if !inked(tt, list.Bounds, accent) {
		t.Fatal("the table of contents drew no line until another event brought a frame")
	}
}

type activeTab struct{ info tabtypes.Info }

func (a activeTab) ActiveTab() (tabtypes.Info, bool) { return a.info, true }
func (a activeTab) Open(string, *tabtypes.Nav, bool) {}

func inked(tt *ui.Tester, r ui.Rect, ink s.Color) bool {
	pic := tt.Image()
	scale := float32(pic.Bounds().Dx()) / 900
	for y := int(r.Y * scale); y < int((r.Y+r.H)*scale); y++ {
		for x := int(r.X * scale); x < int((r.X+22)*scale); x++ {
			c := pic.RGBAAt(x, y)
			if absDiff(c.R, ink.R)+absDiff(c.G, ink.G)+absDiff(c.B, ink.B) <= 24 {
				return true
			}
		}
	}
	return false
}

func absDiff(a, b uint8) int { return max(int(a), int(b)) - min(int(a), int(b)) }
