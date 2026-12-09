package shortcuts

import (
	"sort"
	"strings"

	"github.com/cunninghamcard-bit/acard-ui/components/emptystate"
	"github.com/cunninghamcard-bit/acard-ui/components/searchfield"
	"github.com/cunninghamcard-bit/acard-ui/components/shortcutrecorder"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/settings"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

func (s *Shortcuts) matching(query string) []actions.Command {
	tokens := strings.Fields(strings.ToLower(query))
	var out []actions.Command
	for _, cmd := range s.actions.Commands() {
		if cmd.Title == "" {
			continue
		}
		hay := strings.ToLower(cmd.Title + " " + cmd.ID)
		ok := true
		for _, tok := range tokens {
			ok = ok && strings.Contains(hay, tok)
		}
		if ok {
			out = append(out, cmd)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

func (s *Shortcuts) hotkeysTab() {
	filterSig := ui.NewSignal(s.filter)
	ui.Effect(func() {
		if q := filterSig.Get(); q != s.filter {
			s.filter = q
		}
	})
	aui.SettingsSection("Hotkeys", func() {
		sf := searchfield.SearchField(filterSig, searchfield.SearchFieldProps{Placeholder: "Search commands..."})
		sf.Key("hotkeys:search").Label("Search commands").Style(style.Width(style.Fill))
		ui.Dynamic(func() {
			cmds := s.matching(filterSig.Get())
			if len(cmds) == 0 {
				emptystate.EmptyState(emptystate.EmptyStateProps{
					Title:       "No matching commands",
					Description: "Try another command name or clear the search.",
					IconKey:     "search",
					Icon:        func() ui.Element { return ui.Icon(icon.Search.SVG()).Style(style.Width(20), style.Height(20)) },
				}).Key("hotkeys:empty")
				return
			}
			for _, cmd := range cmds {
				c := cmd
				aui.PreferenceRow(c.Title, c.ID, func() { s.commandHotkeys(c) })
			}
		})
	})
}

func (s *Shortcuts) commandHotkeys(cmd actions.Command) {
	hs := s.Effective(cmd)
	cur := ""
	if len(hs) > 0 {
		cur = hotkeyToRecorder(hs[0])
	}
	defs := Defaults(cmd.Keys)
	def := ""
	if len(defs) > 0 {
		def = hotkeyToRecorder(defs[0])
	}
	resetTo := def
	shortcutrecorder.ShortcutRecorder(ui.NewSignal(cur), shortcutrecorder.ShortcutRecorderProps{
		Label:        cmd.Title,
		HideLabel:    true,
		DefaultValue: def,
		ResetValue:   &resetTo,
		Bindings:     s.otherBindings(cmd),
		Placeholder:  "Record shortcut",
		OnValueChange: func(next string, replaced *shortcutrecorder.ShortcutBinding) {
			s.applyRecorded(cmd, def, next, replaced)
		},
	}).Key("recorder:" + cmd.ID).Style(style.Width(260))
}

func (s *Shortcuts) otherBindings(cmd actions.Command) []shortcutrecorder.ShortcutBinding {
	var out []shortcutrecorder.ShortcutBinding
	for _, other := range s.actions.Commands() {
		if other.ID == cmd.ID || other.Title == "" {
			continue
		}
		for _, h := range s.Effective(other) {
			if rec := hotkeyToRecorder(h); rec != "" {
				out = append(out, shortcutrecorder.ShortcutBinding{
					Shortcut: rec,
					Label:    other.Title,
				})
			}
		}
	}
	return out
}

func (s *Shortcuts) applyRecorded(cmd actions.Command, def, next string, replaced *shortcutrecorder.ShortcutBinding) {
	if replaced != nil {
		if h, ok := recorderToHotkey(replaced.Shortcut); ok {
			s.unbindMatching(cmd.ID, h)
		}
	}
	if next == "" {
		if def == "" {
			s.settings.Unset(settings.Hotkeys, cmd.ID)
		} else {
			s.settings.Set(settings.Hotkeys, cmd.ID, []Hotkey{})
		}
		return
	}
	if next == def {
		s.settings.Unset(settings.Hotkeys, cmd.ID)
		return
	}
	if h, ok := recorderToHotkey(next); ok {
		s.settings.Set(settings.Hotkeys, cmd.ID, []Hotkey{h})
	}
}

func (s *Shortcuts) unbindMatching(exceptID string, target Hotkey) {
	want, ok := signature(target)
	if !ok {
		return
	}
	for _, other := range s.actions.Commands() {
		if other.ID == exceptID {
			continue
		}
		hs := s.Effective(other)
		var kept []Hotkey
		changed := false
		for _, h := range hs {
			if b, ok := signature(h); ok && b == want {
				changed = true
				continue
			}
			kept = append(kept, h)
		}
		if changed {
			if kept == nil {
				kept = []Hotkey{}
			}
			s.settings.Set(settings.Hotkeys, other.ID, kept)
		}
	}
}

func hotkeyToRecorder(h Hotkey) string {
	key := hotkeyKeyToRecorder(h.Key)
	if key == "" {
		return ""
	}
	var parts []string
	for _, m := range []string{"Mod", "Ctrl", "Alt", "Shift", "Meta"} {
		for _, hm := range h.Modifiers {
			if hm == m {
				parts = append(parts, strings.ToLower(m))
				break
			}
		}
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

func recorderToHotkey(s string) (Hotkey, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return Hotkey{}, false
	}
	parts := strings.Split(s, "+")
	var mods []string
	var key string
	for _, p := range parts {
		switch p {
		case "mod":
			mods = append(mods, "Mod")
		case "ctrl":
			mods = append(mods, "Ctrl")
		case "alt":
			mods = append(mods, "Alt")
		case "shift":
			mods = append(mods, "Shift")
		case "meta":
			mods = append(mods, "Meta")
		default:
			key = recorderKeyToHotkey(p)
		}
	}
	if key == "" {
		return Hotkey{}, false
	}
	if mods == nil {
		mods = []string{}
	}
	return Hotkey{Modifiers: mods, Key: key}, true
}

func hotkeyKeyToRecorder(k string) string {
	switch k {
	case "ArrowUp":
		return "up"
	case "ArrowDown":
		return "down"
	case "ArrowLeft":
		return "left"
	case "ArrowRight":
		return "right"
	case "PageUp":
		return "pageup"
	case "PageDown":
		return "pagedown"
	case "Enter", "Escape", "Backspace", "Delete", "Tab", "Space", "Home", "End":
		return strings.ToLower(k)
	}
	if len(k) == 1 {
		return strings.ToLower(k)
	}
	if strings.HasPrefix(k, "F") && len(k) >= 2 && len(k) <= 3 {
		return strings.ToLower(k)
	}
	return strings.ToLower(k)
}

func recorderKeyToHotkey(k string) string {
	switch k {
	case "up":
		return "ArrowUp"
	case "down":
		return "ArrowDown"
	case "left":
		return "ArrowLeft"
	case "right":
		return "ArrowRight"
	case "pageup":
		return "PageUp"
	case "pagedown":
		return "PageDown"
	case "enter":
		return "Enter"
	case "escape":
		return "Escape"
	case "backspace":
		return "Backspace"
	case "delete":
		return "Delete"
	case "tab":
		return "Tab"
	case "space":
		return "Space"
	case "home":
		return "Home"
	case "end":
		return "End"
	}
	if len(k) == 1 {
		upper := strings.ToUpper(k)
		if _, ok := hotkeyKeys[upper]; ok {
			return upper
		}
		if _, ok := hotkeyKeys[k]; ok {
			return k
		}
	}
	upper := strings.ToUpper(k)
	if _, ok := hotkeyKeys[upper]; ok {
		return upper
	}
	return ""
}
