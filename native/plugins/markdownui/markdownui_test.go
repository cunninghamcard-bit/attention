package markdownui

import (
	"context"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

func TestReadingSelectionReadsAfterTheFrame(t *testing.T) {
	app := appearance.New(settings.New(nil, slots.New(nil)), t.TempDir(), func(f func()) { f() })
	raw := "# Title\n\nFirst paragraph sits here.\n\nSecond paragraph follows on.\n\nThird one ends it.\n"
	d := &doc{raw: raw, view: rewrite(raw)}
	v := &Viewer{docs: map[int]*doc{1: d}, app: app}
	tt := ui.NewTester(func() {
		d.md.Theme = app.Markdown(false)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
			d.readingPicks = picks(markdown.View(d.view, &d.md))
		})
	}, 700, 500)
	tt.Frame()
	from, ok1 := tt.Find("Second paragraph follows on.")
	to, ok2 := tt.Find("Third one ends it.")
	if !ok1 || !ok2 {
		t.Fatalf("paragraphs not drawn: %v", tt.Texts())
	}
	tt.Press(from.X+2, from.Y+from.H/2)
	tt.Move(to.X+to.W-2, to.Y+to.H/2)
	tt.Release(to.X+to.W-2, to.Y+to.H/2)
	tt.Frame()
	sel, ok := v.selection(1)
	if !ok || sel.From != 5 || sel.To != 7 {
		t.Fatalf("selection = %+v, %v; want lines 5-7", sel, ok)
	}
}

func TestReadingCountsCJKWordsAsWordcountDoes(t *testing.T) {
	app := appearance.New(settings.New(nil, slots.New(nil)), t.TempDir(), func(f func()) { f() })
	app.IsDark = func() bool { return false }
	text := "---\ntags: [a]\n---\n# 标题\n\n中文的字一个算一个词，and English words.\n"
	fs := fsplugin.FS{Read: func(context.Context, string, int64) (fsplugin.File, error) { return fsplugin.File{Text: text}, nil }}
	posts := make(chan func(), 4)
	types := tabtypes.New(func() {})
	v, off := Register(t.Context(), fs, shell.New(), actions.New(), types, nil, app, func(f func()) { posts <- f })
	t.Cleanup(off)
	typ, _ := types.Get(ID)
	props := tabtypes.Props{Info: tabtypes.Info{ID: 1, Kind: Kind, Path: "/n/a.md", Version: 1}}
	tt := ui.NewTester(func() { typ.Body(props) }, 700, 500)
	tt.Frame()
	(<-posts)()
	tt.Frame()
	if r, ok := v.Reading(1); !ok || r.Words != 15 {
		t.Fatalf("Reading = %d words, %v; want 15, the CLI's wordcount", r.Words, ok)
	}
}
