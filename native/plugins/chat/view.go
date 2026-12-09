package chat

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cunninghamcard-bit/acard-ui/components/button"
	"github.com/cunninghamcard-bit/acard-ui/components/input"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cunninghamcard-bit/attention/native/internal/dim"
	"github.com/cunninghamcard-bit/attention/native/internal/fuzzy"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
	aui "github.com/cunninghamcard-bit/attention/native/ui"
)

const (
	columnWidth = 760
	maxQuote    = 40
)

// body is a Chat tab: the messages, the reply streaming in, and the field.
func (ch *Chat) body(p tabtypes.Props) {
	t := ch.thread(strings.TrimPrefix(p.Info.Address, AddressPrefix))

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t == nil {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text("This thread no longer exists.").Style(style.TextColor(style.Palette.TextMuted))
		})
		return
	}
	l := ch.state(t)
	if t.SessionID != "" && !l.loaded && !l.loading {
		ch.load(l)
	}
	if title := ch.title(p.Info.Address); title != p.Info.Title && p.SetTitle != nil {
		p.SetTitle(title)
	}
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		if l.scroll.Y >= l.scroll.MaxY {
			l.scroll.Y = math.MaxFloat32
		}
		ui.ScrollView().Key(fmt.Sprintf("chat-%d", p.Info.ID)).TrackScroll(&l.scroll).Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(24, 24, 16, 24)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MaxWidth(columnWidth), style.Gap(18)).Selectable().Children(func() {
					ch.messages(l)
				})
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 24, 18, 24)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(columnWidth)).Children(func() { ch.composer(l) })
		})
	})
}

func (ch *Chat) messages(l *live) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(l.messages) == 0 && l.sent == "" && !l.loading {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(64, 0, 0, 0), style.Align(style.Center)).Children(func() {
			ui.Icon(icon.Sparkles.SVG()).Size(22, 22).Style(style.TextColor(style.Palette.TextMuted))
			ui.Text("Ask dim about "+filepath.Base(l.thread.Cwd)).Style(style.FontSize(15), style.TextColor(style.Palette.Text))
			ui.Text("Select text in a file and press "+shortcut()+" to quote it here.").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if l.loading {
		ui.Text("Loading the thread…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	}
	ms := l.messages
	// A running turn's committed steps and its uncommitted output read as one reply.
	merge := l.running && l.sent == "" && len(ms) > 0 && ms[len(ms)-1].Role == dim.Assistant
	for i, m := range ms {
		switch {
		case m.Role == dim.User:
			userBubble(m.Text)
		case merge && i == len(ms)-1:
			m.Text, m.Thinking = m.Text+l.stream.Text, m.Thinking+l.stream.Thinking
			ch.reply(l, i, m, true)
		default:
			ch.reply(l, i, m, false)
		}
	}
	if l.sent != "" {
		userBubble(l.sent)
	}
	if !merge && (l.running || l.sent != "" || l.stream.Text != "" || l.stream.Thinking != "") {
		ch.reply(l, -1, l.stream, true)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if l.err != "" {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(aui.TokensOf().Error) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon.TriangleAlert.SVG()).Size(14, 14).Style(style.TextColor(aui.TokensOf().Error), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(aui.TokensOf().Error) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(l.err).Style(style.FontSize(12), style.TextColor(aui.TokensOf().Error), style.Grow(1))
			if l.thread.SessionID != "" && !l.loading && button.Button(button.ButtonProps{Variant: button.ButtonGhost, Size: button.ButtonSm,
				LabelKey: "Retry", Children: func() { ui.Text("Retry") }}).Clicked() {
				l.err, l.loaded = "", false
			}
		})
	}
}

// reply is the assistant's side of a turn: its thinking (folded), the
// tools it used and its text as Markdown, streaming while live.
func (ch *Chat) reply(l *live, i int, m dim.Message, live bool) {
	c := ui.Current()
	th := c.Theme()
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		if m.Thinking != "" {
			open := l.open[i]
			label := "Thought"
			if live && m.Text == "" {
				label = "Thinking…"
			}
			ui.Row().Key(fmt.Sprintf("think-%d", i)).Style(style.Gap(4), style.Align(style.Center), style.Cursor(style.CursorPointer)).Unselectable().Children(func() {
				glyph := icon.ChevronRight
				if open {
					glyph = icon.ChevronDown
				}
				ui.Icon(glyph.SVG()).Size(12, 12).Style(style.TextColor(style.Palette.TextMuted))
				ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}).OnClick(func() { l.open[i] = !open })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if open {
				ui.Text(m.Thinking).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill))
			}
		}
		if len(m.Tools) > 0 {
			ui.Text("Used "+strings.Join(compact(m.Tools), ", ")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
		opts := markdown.Options{Theme: ch.app.Markdown(th.Dark), WrapCode: true}
		switch {
		case live && m.Text == "" && m.Thinking == "":
			ui.Text("…").Style(style.TextColor(style.Palette.TextMuted))
		case live:
			markdown.Stream(m.Text, &opts)
		case m.Text != "":
			markdown.View(m.Text, &opts)
		}
		if m.Failed {
			// TODO(mygo 1.0): .TextColor(aui.TokensOf().Error) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("The turn failed.").Style(style.FontSize(12), style.TextColor(aui.TokensOf().Error))
		}
	})
}

// composer is the quote being asked about, the field and Send or Stop.
func (ch *Chat) composer(l *live) {
	k := aui.TokensOf()
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if l.quote != "" {
			// TODO(mygo 1.0): .Background(k.BgField) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start), style.Padding(8, 10), style.Radius(10), style.Background(k.BgField)).Children(func() {
				ui.Text(clip(l.quote, maxQuote)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				x := button.Button(button.ButtonProps{Label: "Remove the quote", Variant: button.ButtonGhost, Size: button.ButtonSm,
					Children: func() { ui.Icon(icon.X.SVG()).Size(12, 12) }}).Size(24, 24).MinHeight(24).PaddingX(0).Shrink(0)
				if x.Clicked() {
					l.quote = ""
				}
			})
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			var field ui.Element
			ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				field = input.Input(&l.draft, input.InputProps{Placeholder: "Ask about " + filepath.Base(l.thread.Cwd) + "…"}).
					Label("Ask dim")
			})
			if l.focus {
				field.Focus()
				l.focus = false
			}
			if field.Submitted() {
				ch.send(l)
			}
			label, glyph, act := "Send", icon.Send, func() { ch.send(l) }
			if l.running && !l.busy {
				label, glyph, act = "Stop", icon.Square, func() { ch.stop(l) }
			}
			labelled(button.ButtonSecondary, "", glyph, label).OnClick(func() {
				act()
			})
		})
	})
}

// threadItems are the threads matching query, last used first.
func (ch *Chat) threadItems(query string) []slots.PaletteItem {
	ts := slices.Clone(ch.threads)
	slices.SortStableFunc(ts, func(a, b *Thread) int { return b.Used.Compare(a.Used) })
	text := func(t *Thread) string { return ch.title(AddressPrefix+t.ID) + " " + filepath.Base(t.Cwd) }
	var picked []*Thread
	if strings.TrimSpace(query) == "" {
		picked = ts[:min(len(ts), 30)]
	} else {
		for _, r := range fuzzy.Rank(query, len(ts), func(i int) string { return text(ts[i]) }, 30) {
			picked = append(picked, ts[r.Index])
		}
	}
	out := make([]slots.PaletteItem, 0, len(picked))
	for _, t := range picked {
		out = append(out, slots.PaletteItem{Key: "thread:" + t.ID, Label: ch.title(AddressPrefix + t.ID),
			Detail: filepath.Base(t.Cwd) + " · " + ago(t.Used), Icon: icon.MessageCircle.SVG(), Hint: "Open thread",
			Choose: func(bool) { ch.openThread(t, false) }})
	}
	return out
}

func userBubble(text string) {
	k := aui.TokensOf()
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		// TODO(mygo 1.0): .Background(k.BgField) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(style.MaxWidth(columnWidth*0.8), style.Padding(10, 14), style.Radius(14), style.Background(k.BgField), style.TextColor(style.Palette.
			Text))
	})
}

func labelled(variant button.ButtonVariant, size button.ButtonSize, glyph icon.Icon, label string) ui.Element {
	return button.Button(button.ButtonProps{Variant: variant, Size: size, LabelKey: label, Children: func() {
		ui.Icon(glyph.SVG()).Size(14, 14)
		ui.Text(label)
	}})
}

// compact is names without repeats, in first-use order.
func compact(names []string) []string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// clip is s cut to its first n lines.
func clip(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n") + "\n…"
}

func ago(t time.Time) string {
	switch d := time.Since(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("Jan 2")
	}
}
