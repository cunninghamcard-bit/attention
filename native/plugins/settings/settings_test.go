package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
)

// The modal is Arc's dialog around the settings surface: the tab's title in
// the dialog's header, the surface inside it, and Escape closing it, which
// the dialog's base reports through the open state.
func TestViewDrawsTheModalAndEscapeClosesIt(t *testing.T) {
	t.Setenv("ATTENTION_CONFIG_DIR", t.TempDir())
	sl := slots.New(func() {})
	s := New(nil, sl)
	t.Cleanup(sl.RegisterSettingsSection(slots.SettingsSection{ID: "app", Title: "Editor", View: func(c *ui.Context) {
		ui.Text(c, "Editor body")
	}}))
	s.Open("")
	tt := ui.NewTester(func(c *ui.Context) { s.View(c) }, 1000, 700)
	tt.Frame()
	if !tt.HasText("Editor body") || !tt.HasText("Close dialog") {
		t.Fatalf("the settings modal did not draw: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if s.open {
		t.Fatal("Escape through the dialog did not close the modal")
	}
}
