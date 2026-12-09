// Package shell is the shell plugin (RFC 0001 §5.4, §5.7): the window, root
// view, and main-thread posting.
package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arcships/rutis/go/rutis"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Plugin opens the window when it loads and closes it when it unloads.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name: "shell",
	Apply: func(ctx *rutis.Ctx, _ struct{}) error {
		sh := New()
		sh.hidden = os.Getenv("ATTENTION_HIDDEN") != ""
		var unloading atomic.Bool
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:                "attention",
			Width:                1280,
			Height:               820,
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 19, Y: 9},
			TitleBarHeight:       30,
			Content:              ui.View(sh.View),
			Hidden:               sh.hidden,
		})
		if sh.hidden {
			w.ShowInactive()
			w.Minimize()
		}
		w.OnClose(func(e *mygo.CloseEvent) {
			if !unloading.Load() {
				e.PreventDefault()
				mygo.App.Quit()
			}
		})
		sh.SetWindow(w)
		ctx.Provide("shell", sh)
		ctx.Effect(func(context.Context) error {
			unloading.Store(true)
			sh.SetWindow(nil)
			w.Destroy()
			return nil
		})
		return nil
	},
})

// Shell owns the window, root view, and main-thread queue.
type Shell struct {
	mu      sync.Mutex
	win     *mygo.Window
	hidden  bool
	root    *ui.Signal[func()]
	rev     *ui.Signal[uint64]
	pending []func()
}

// New creates a Shell instance.
func New() *Shell {
	return &Shell{
		root: ui.NewSignalFunc((func())(nil), func(_, _ func()) bool { return false }),
		rev:  ui.NewSignal(uint64(0)),
	}
}

// Ready reports whether the window is up.
func (s *Shell) Ready(context.Context) (bool, error) { return s.Window() != nil, nil }

// SetWindow sets the window, or nil when closed. Posts made before there was
// a window run on the new one.
func (s *Shell) SetWindow(w *mygo.Window) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.win = w
	queued := s.pending
	s.pending = nil
	s.mu.Unlock()
	if w != nil {
		for _, fn := range queued {
			w.Update(fn)
		}
	}
}

// Window is the shell's window, nil when there is none.
func (s *Shell) Window() *mygo.Window {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.win
}

// Invalidate marks the window for redraw when open.
func (s *Shell) Invalidate() {
	if s == nil {
		return
	}
	s.rev.Set(s.rev.Peek() + 1)
	if w := s.Window(); w != nil {
		w.Invalidate()
	}
}

// SetRoot installs the view the window draws; off removes it.
func (s *Shell) SetRoot(view func()) (off func()) {
	if s == nil {
		return func() {}
	}
	s.root.Set(view)
	s.Invalidate()
	return func() {
		s.root.Set(nil)
		s.Invalidate()
	}
}

// Update runs fn on the main thread, then redraws.
func (s *Shell) Update(fn func()) {
	if s == nil {
		fn()
		return
	}
	wrapped := func() {
		fn()
		s.rev.Set(s.rev.Peek() + 1)
	}
	s.mu.Lock()
	w := s.win
	if w == nil {
		s.pending = append(s.pending, wrapped)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	w.Update(wrapped)
}

// View is the window's content.
func (s *Shell) View() {
	ui.Dynamic(func() {
		_ = s.rev.Get()
		if r := s.root.Get(); r != nil {
			r()
			return
		}
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Background)).Children(func() {
			ui.Text("Loading…").Style(style.TextColor(style.Palette.TextMuted))
		})
	})
}

// Show shows the window and gives it the keyboard, activating the app; false,
// leaving it alone, when the window runs hidden (ATTENTION_HIDDEN).
func (s *Shell) Show() bool {
	return s.attend(func(w *mygo.Window) {
		if w != nil {
			w.Show()
			w.Focus()
		}
	})
}

// Focus gives the window the keyboard, activating the app, unless it runs
// hidden.
func (s *Shell) Focus() {
	s.attend(func(w *mygo.Window) {
		if w != nil {
			w.Focus()
		}
	})
}

// OpenDialog runs mygo's open dialog over the window; an error, and no dialog,
// when the window runs hidden.
func (s *Shell) OpenDialog(o mygo.OpenDialogOptions) (paths []string, err error) {
	err = errors.New("the window is hidden (ATTENTION_HIDDEN)")
	s.attend(func(w *mygo.Window) {
		o.Parent = w
		paths, err = mygo.Dialog.Open(o)
	})
	return paths, err
}

// attend runs fn, which takes the user's attention, unless the window runs
// hidden; it reports whether fn ran.
func (s *Shell) attend(fn func(w *mygo.Window)) bool {
	if s.hidden {
		return false
	}
	fn(s.Window())
	return true
}

// OnMain runs fn on the main thread and waits for it.
func OnMain[T any](ctx context.Context, s *Shell, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	if s.Window() == nil {
		var zero T
		return zero, fmt.Errorf("the window is closed")
	}
	done := make(chan result, 1)
	s.Update(func() {
		v, err := fn()
		done <- result{v, err}
	})
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case <-timer.C:
		var zero T
		return zero, fmt.Errorf("the window did not respond")
	}
}
