// Package notice provides a window-wide toast notification stack backed by
// acard-ui's toaststack component (RFC 0009 Batch 2).
package notice

import (
	"context"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/components/toaststack"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
)

const (
	// ID is the plugin's and overlay's name.
	ID = "notice"
	// overlayOrder places notifications above normal panels and dialogs.
	overlayOrder = 90
)

// Plugin provides "notice" and draws the toast stack overlay while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "slots"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh *shell.Shell
			sl *slots.Registry
		)
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("slots", &sl); err != nil {
			return err
		}
		svc := New(sh.Update)
		rctx.Provide(ID, svc)
		off := sl.RegisterOverlay(slots.Overlay{
			ID:    ID,
			Order: overlayOrder,
			View:  svc.view,
		})
		rctx.Effect(func(context.Context) error {
			off()
			return nil
		})
		return nil
	},
})

// Service queues non-blocking toast notifications on the UI main thread.
type Service struct {
	post  func(func())
	store *toaststack.ToastStackStore
}

// New constructs a notice service that dispatches store mutations through post.
func New(post func(func())) *Service {
	return &Service{
		post:  post,
		store: toaststack.NewToastStackStore(toaststack.ToastStackProviderProps{}),
	}
}

// Info displays an informational toast.
func (s *Service) Info(title, description string) {
	s.Show(toaststack.ToastStackOptions{Type: toaststack.ToastStackInfo, Title: title, Description: description})
}

// Success displays a success toast.
func (s *Service) Success(title, description string) {
	s.Show(toaststack.ToastStackOptions{Type: toaststack.ToastStackSuccess, Title: title, Description: description})
}

// Warning displays a warning toast.
func (s *Service) Warning(title, description string) {
	s.Show(toaststack.ToastStackOptions{Type: toaststack.ToastStackWarning, Title: title, Description: description})
}

// Error displays an error toast.
func (s *Service) Error(title, description string) {
	s.Show(toaststack.ToastStackOptions{Type: toaststack.ToastStackError, Title: title, Description: description})
}

// Show enqueues a toast with full options; safe to call from any goroutine.
func (s *Service) Show(o toaststack.ToastStackOptions) {
	if s == nil {
		return
	}
	s.run(func() { s.store.Toast(o) })
}

// Dismiss closes a toast by ID; safe to call from any goroutine.
func (s *Service) Dismiss(id string) {
	if s == nil {
		return
	}
	s.run(func() { s.store.Dismiss(id) })
}

// Count returns the number of active toasts (main thread / tests).
func (s *Service) Count() int {
	if s == nil {
		return 0
	}
	return s.store.Count()
}

func (s *Service) run(fn func()) {
	if s.post != nil {
		s.post(fn)
		return
	}
	fn()
}

func (s *Service) view() {
	if s.store.Count() == 0 {
		return
	}
	ui.Box().Key("notice:overlay").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill)).PassThrough(true).Children(func() {
		toaststack.ToastStack(s.store, toaststack.ToastStackProps{
			Position: toaststack.ToastStackBottomRight,
		}).Key("notice:stack").Style(style.Width(style.Fill), style.Height(style.Fill)).PassThrough(true)
	})
}
