package shortcuts

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Regression: "Ctrl ," split at its comma and bound nothing.
func TestTheCommaKeyBinds(t *testing.T) {
	if b := Parse("Ctrl Comma"); len(b) != 1 || b[0] != (Binding{Mods: ui.Cmd, Key: ui.KeyComma}) {
		t.Fatalf("Ctrl Comma = %v", b)
	}
	if got := Format(Defaults("Ctrl Comma")[0]); got != "Ctrl + ," {
		t.Fatalf("label %q", got)
	}
}

func TestRecorderRoundTrip(t *testing.T) {
	cases := []struct {
		hk  Hotkey
		rec string
	}{
		{Hotkey{Modifiers: []string{"Mod", "Shift"}, Key: "K"}, "mod+shift+k"},
		{Hotkey{Modifiers: []string{"Mod"}, Key: ","}, "mod+,"},
		{Hotkey{Modifiers: []string{"Alt"}, Key: "ArrowLeft"}, "alt+left"},
		{Hotkey{Modifiers: []string{}, Key: "F2"}, "f2"},
	}
	for _, tc := range cases {
		if got := hotkeyToRecorder(tc.hk); got != tc.rec {
			t.Fatalf("hotkeyToRecorder(%+v) = %q, want %q", tc.hk, got, tc.rec)
		}
		got, ok := recorderToHotkey(tc.rec)
		if !ok {
			t.Fatalf("recorderToHotkey(%q) failed", tc.rec)
		}
		if got.Key != tc.hk.Key || !slices.Equal(got.Modifiers, tc.hk.Modifiers) {
			t.Fatalf("recorderToHotkey(%q) = %+v, want %+v", tc.rec, got, tc.hk)
		}
	}
}
