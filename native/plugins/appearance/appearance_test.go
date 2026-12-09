package appearance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	acard "github.com/cunninghamcard-bit/acard-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

func TestAppearanceSyncAndThemeFiles(t *testing.T) {
	dir := t.TempDir()
	data, err := builtinThemes.ReadFile("themes/base46/one_light.json")
	if err != nil {
		t.Fatal(err)
	}
	var custom map[string]any
	if err := json.Unmarshal(data, &custom); err != nil {
		t.Fatal(err)
	}
	custom["name"] = "custom"
	custom["base_16"].(map[string]any)["base0E"] = "#aa00bb"
	if data, err = json.Marshal(custom); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	sl := slots.New(nil)
	set := settings.New(nil, sl)
	set.Set(settings.Appearance, "theme", "light")
	set.Set(settings.Appearance, "iconTheme", "zed")
	set.Set(settings.Appearance, "showFileIcons", false)

	a := New(set, dir, func(f func()) { f() })
	a.IsDark = func() bool { return true }
	if len(a.cat.errs) > 0 {
		t.Fatalf("catalog errors: %v", a.cat.errs)
	}
	if light, dark := len(a.ThemeNames(false)), len(a.ThemeNames(true)); light != 22 || dark != 77 {
		t.Fatalf("themes = %d light, %d dark, want base46's 21 and 77 and the custom one", light, dark)
	}
	if a.Dark() {
		t.Fatal("expected the light theme to be light")
	}
	if a.Icons().Show {
		t.Fatal("expected file icons hidden")
	}
	if got := a.Editor(false).Tokens[editor.TokenKeyword].Color; got != s.Hex("#a626a4") {
		t.Fatalf("one_light keyword color = %+v, want base0E #a626a4", got)
	}

	set.Set(settings.Appearance, "lightTheme", "custom")
	if got := a.Editor(false).Tokens[editor.TokenKeyword].Color; got != s.Hex("#aa00bb") {
		t.Fatalf("custom keyword color = %+v, want #aa00bb", got)
	}

	tt := ui.NewTester(a.View, 900, 900)
	tt.Frame()
}

func TestSettingsGroupsStayRaised(t *testing.T) {
	a := New(settings.New(nil, slots.New(nil)), t.TempDir(), func(f func()) { f() })
	for _, dark := range []bool{false, true} {
		a.IsDark = func() bool { return dark }
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(a.UI())
			// TODO(mygo 1.0): .Background(a.UI().Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(a.UI().Background), s.Padding(16)).Children(func() { a.View() })
		}, 760, 720)
		tt.SetDark(dark)
		tt.Frame()
		r, ok := tt.Find("Base color scheme")
		if !ok {
			t.Fatalf("dark=%v: no Base color scheme row", dark)
		}
		got, want := tt.Image().RGBAAt(int(r.X)-6, int(r.Y+r.H/2)), a.of(dark).tokens.BgRaised
		if d := max(diff(got.R, want.R), diff(got.G, want.G), diff(got.B, want.B)); d > 2 {
			t.Fatalf("dark=%v: settings group = %v, want the raised surface %v", dark, got, want)
		}
	}
}

func TestBordersDrawInTheAppsBorderColors(t *testing.T) {
	set := settings.New(nil, slots.New(nil))
	set.Set(settings.Appearance, "theme", "light")
	a := New(set, t.TempDir(), func(f func()) { f() })
	var b Borders
	var k aui.Tokens
	var in, out acard.Tokens
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.UI())
		k = *aui.TokensOf()
		b.View(func() { in = *acard.TokensOf() })
		out = *acard.TokensOf()
	}, 200, 200)
	tt.Frame()
	if in.Border != k.Border || in.BorderStrong != k.BorderStrong {
		t.Fatalf("borders inside = %+v / %+v, want the app's %+v / %+v", in.Border, in.BorderStrong, k.Border, k.BorderStrong)
	}
	if out.Border != k.Border.Alpha(0) || out.BorderStrong != k.BorderStrong.Alpha(0) {
		t.Fatalf("borders after = %+v / %+v, want them clear again", out.Border, out.BorderStrong)
	}
}

// A dark palette's grey_fg is far under its page: a placeholder in it reads
// as disabled text (the hotkeys' "Record shortcut"). TextTertiary is lifted
// to its floor there, still a step under TextSecondary — and so is
// TextSecondary itself, whose 60% white sat under the light side's floor.
func TestDarkPlaceholderIsLegible(t *testing.T) {
	set := settings.New(nil, slots.New(nil))
	a := New(set, t.TempDir(), func(f func()) { f() })
	a.IsDark = func() bool { return true }
	k := a.of(true).tokens
	secondary := contrast(k.TextSecondary.Over(k.BgPage), k.BgPage)
	if secondary < mutedTextContrast {
		t.Errorf("TextSecondary is %v against the page, want at least %v", secondary, mutedTextContrast)
	}
	got := contrast(k.TextTertiary.Over(k.BgPage), k.BgPage)
	if got < placeholderContrast {
		t.Errorf("TextTertiary is %v against the page, want at least %v", got, placeholderContrast)
	}
	if got >= secondary {
		t.Errorf("TextTertiary is not a step under TextSecondary: %v against %v", got, secondary)
	}
	// Lifted, not merely the palette's own grey_fg.
	th := a.cat.theme(DefaultDarkTheme, true)
	page := th.color("black")
	if raw := contrast(th.color("grey_fg").Over(page), page); got <= raw {
		t.Errorf("TextTertiary is %v against the page, no better than the palette's grey_fg at %v", got, raw)
	}
}

func diff(a, b uint8) uint8 { return max(a, b) - min(a, b) }
