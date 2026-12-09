package layout

import (
	"encoding/json"
	"testing"

	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
)

func TestPanelStateRoundTrips(t *testing.T) {
	sl := slots.New(nil)
	var got string
	off := sl.RegisterPanel(slots.Panel{ID: "search", Title: "search", Icon: icon.Search.SVG(), Dock: slots.Sidebar,
		View:    func(_ slots.PanelProps) { ui.Text("body") },
		State:   func() json.RawMessage { data, _ := json.Marshal(got + "-saved"); return data },
		Restore: func(st json.RawMessage) { got = string(st) },
	})
	t.Cleanup(off)
	app := appearance.New(settings.New(nil, sl), t.TempDir(), func(f func()) { f() })
	app.IsDark = func() bool { return false }
	l := New(nil, sl, app)
	l.Restore(state{PanelOpen: true, PanelStates: map[string]json.RawMessage{"search": json.RawMessage(`"q"`), "gone": json.RawMessage(`1`)}})
	if s := l.Snapshot(); string(s.PanelStates["search"]) != `"q"` {
		t.Fatalf("before the first draw the saved state is kept: %s", s.PanelStates["search"])
	}
	tt := ui.NewTester(l.View, 1000, 700)
	tt.Frame()
	if got != `"q"` {
		t.Fatalf("Restore got %q", got)
	}
	s := l.Snapshot()
	if string(s.PanelStates["search"]) != `"\"q\"-saved"` || string(s.PanelStates["gone"]) != `1` {
		t.Fatalf("panel states = %s / %s", s.PanelStates["search"], s.PanelStates["gone"])
	}
}

// The status line is the center pane's footer (RFC 0003: the card holds the
// tab), not the sidebar's: under the card, in its width, where the tab's
// reading is, and out of the column that picks a panel.
func TestStatusIsTheCentersFooter(t *testing.T) {
	sl := slots.New(nil)
	app := appearance.New(settings.New(nil, sl), t.TempDir(), func(f func()) { f() })
	app.IsDark = func() bool { return false }
	t.Cleanup(sl.SetCenter(func() { ui.Box().Style(style.Grow(1), style.Width(style.Fill)).Label("center:body") }))
	t.Cleanup(sl.SetChrome(slots.Chrome{Status: func() {
		ui.Text("12:3").Style(style.FontSize(12), style.SingleLine(true), style.NoShrink(true))
	}}))
	l := New(nil, sl, app)
	tt := ui.NewTester(l.View, 1000, 700)
	tt.Frame()

	body, ok := tt.Find("center:body")
	if !ok {
		t.Fatal("the center drew no body")
	}
	status, ok := tt.Find("12:3")
	if !ok {
		t.Fatal("the status line is not drawn")
	}
	if status.Y < body.Y+body.H {
		t.Errorf("the status line at %v is not under the center's body, which ends at %v", status.Y, body.Y+body.H)
	}
	if status.X < 500 {
		t.Errorf("the status line at %v is not against the right of the center's footer", status.X)
	}
	if status.Y+status.H > 700 {
		t.Errorf("the status line at %v runs past the window's bottom", status.Y+status.H)
	}
	// The sidebar's footer holds the settings and panel buttons, no status.
	if status.X <= l.leftWidth {
		t.Errorf("the status line at %v is still in the sidebar", status.X)
	}
}

// The tree takes most of the context column: its weight against the
// sections under it, 3 to 1.
func TestTheTreeOutweighsTheSections(t *testing.T) {
	sl := slots.New(nil)
	app := appearance.New(settings.New(nil, sl), t.TempDir(), func(f func()) { f() })
	app.IsDark = func() bool { return false }
	for _, p := range []struct {
		id     string
		title  string
		weight int
	}{{"file-explorer", "Project", 3}, {"outline", "Outline", 1}, {"backlink", "Backlinks", 1}} {
		body := p.id + ":body"
		t.Cleanup(sl.RegisterPanel(slots.Panel{ID: p.id, Title: p.title, Icon: icon.Folder.SVG(),
			Dock: slots.Context, Weight: p.weight,
			View: func(_ slots.PanelProps) { ui.Box().Style(style.Grow(1), style.Width(style.Fill)).Label(body) }}))
	}
	l := New(nil, sl, app)
	l.RevealPanel("file-explorer")
	tt := ui.NewTester(l.View, 1000, 700)
	tt.Frame()

	tree, ok := tt.Find("file-explorer:body")
	if !ok {
		t.Fatal("the tree did not draw")
	}
	outline, ok := tt.Find("outline:body")
	if !ok {
		t.Fatal("the outline did not draw")
	}
	backlink, ok := tt.Find("backlink:body")
	if !ok {
		t.Fatal("the backlinks did not draw")
	}
	if tree.H < 2.5*outline.H || tree.H < 2.5*backlink.H {
		t.Errorf("the tree is %v tall against %v and %v: it does not take most of the column", tree.H, outline.H, backlink.H)
	}
	if d := outline.H - backlink.H; d > 1 || d < -1 {
		t.Errorf("the sections are %v and %v tall, want them equal", outline.H, backlink.H)
	}
	if backlink.Y+backlink.H > 700 {
		t.Errorf("the last section ends at %v, past the window's bottom", backlink.Y+backlink.H)
	}
}
