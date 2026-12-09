// Package webviewpanel is webview-panel-ui (RFC 0001 §5.11, §6): the
// fallback for a third party's UI, in any language and with no rebuild.
// Its "webview-panels" service takes a panel of a URL or of HTML, which it
// shows in a dock with a web view: a window set into the window, not
// native UI.
package webviewpanel

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/arcships/rutis/go/rutis"
	"github.com/cunninghamcard-bit/acard-ui/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/textdoc"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
)

// ID is the plugin's name.
const ID = "webview-panel-ui"

// Plugin provides "webview-panels" while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "slots"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var sh *shell.Shell
		var sl *slots.Registry
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("slots", &sl); err != nil {
			return err
		}
		s := &Service{sh: sh, sl: sl, panels: map[string]*panel{}}
		rctx.Provide("webview-panels", s)
		rctx.Effect(func(context.Context) error {
			s.mu.Lock()
			panels := s.panels
			s.panels = map[string]*panel{}
			s.mu.Unlock()
			for _, pn := range panels {
				pn.close()
			}
			return nil
		})
		return nil
	},
})

// Panel is a panel another process asks for.
type Panel struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Dock  string `json:"dock"` // "left" or "right" (the default)
	Order int    `json:"order"`
	URL   string `json:"url"`  // the page; or
	HTML  string `json:"html"` // the page's HTML, when no URL
	Icon  string `json:"icon"` // optional SVG markup
}

// panel is a registered panel and its web view, made when first drawn.
type panel struct {
	sh   *shell.Shell
	spec Panel
	off  func()
	view *mygo.WebView
	err  string
}

func (pn *panel) close() {
	pn.off()
	pn.sh.Update(func() {
		if pn.view != nil {
			pn.view.Destroy()
			pn.view = nil
		}
	})
}

// draw shows the panel's web view, making it the first time. Main thread.
func (pn *panel) draw() {
	if pn.view == nil && pn.err == "" {
		w := pn.sh.Window()
		if w == nil {
			pn.err = "No window to show the panel in."
		} else if v, err := w.NewWebView(mygo.WebViewOptions{URL: pn.spec.URL}); err != nil {
			pn.err = err.Error()
		} else {
			pn.view = v
			if pn.spec.URL == "" {
				v.Page().LoadHTML(pn.spec.HTML, "")
			}
			id := pn.spec.ID
			v.Page().OnDidFinishLoad(func() { debugf("webview-panel: %s loaded", id) })
		}
	}
	if pn.err != "" {
		textdoc.Centered(pn.err)
		return
	}
	ui.WebView(pn.view).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// Service is the "webview-panels" service.
type Service struct {
	sh     *shell.Shell
	sl     *slots.Registry
	mu     sync.Mutex
	panels map[string]*panel
}

// Register adds p until Unregister or this plugin unloads; a second panel
// with its ID replaces it.
func (s *Service) Register(_ context.Context, p Panel) error {
	if p.ID == "" || p.URL == "" && p.HTML == "" {
		return fmt.Errorf("a web view panel needs an id, and a url or html")
	}
	p.Title = cmp.Or(p.Title, p.ID)
	icon := icon.AppWindow.SVG()
	if p.Icon != "" {
		if svg, err := ui.ParseSVG([]byte(p.Icon)); err == nil {
			icon = svg
		}
	}
	dock := slots.Context
	if p.Dock == "left" {
		dock = slots.Sidebar
	}
	pn := &panel{sh: s.sh, spec: p}
	s.mu.Lock()
	old := s.panels[p.ID]
	if old != nil {
		old.close()
	}
	pn.off = s.sl.RegisterPanel(slots.Panel{ID: "webview:" + p.ID, Title: p.Title, Icon: icon, Dock: dock, Order: 100 + p.Order,
		View: func(_ slots.PanelProps) { pn.draw() }})
	s.panels[p.ID] = pn
	s.mu.Unlock()
	return nil
}

// Unregister removes a panel Register added.
func (s *Service) Unregister(_ context.Context, id string) error {
	s.mu.Lock()
	pn := s.panels[id]
	delete(s.panels, id)
	s.mu.Unlock()
	if pn != nil {
		pn.close()
	}
	return nil
}

func debugf(format string, a ...any) {
	if os.Getenv("ATTENTION_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", a...)
	}
}
