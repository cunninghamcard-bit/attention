// Package textui is the text tab type (RFC 0001 §5.6).
package textui

import (
	"context"

	"github.com/arcships/rutis/go/rutis"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/textdoc"
	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

const (
	ID   = "text-ui"
	Kind = "text"
)

// Plugin registers the text tab type while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "tabTypes", "fs", "appearance", "workspace", "actions"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var (
			sh  *shell.Shell
			tt  *tabtypes.Registry
			fs  fsplugin.FS
			app *appearance.Appearance
			ws  ActiveTabProvider
			act *actions.Service
		)
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("tabTypes", &tt); err != nil {
			return err
		}
		if err := rctx.Use("fs", &fs); err != nil {
			return err
		}
		if err := rctx.Use("appearance", &app); err != nil {
			return err
		}
		if err := rctx.Use("workspace", &ws); err != nil {
			return err
		}
		if err := rctx.Use("actions", &act); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		off := RegisterWithSave(ctx, fs, tt, app, ws, act, sh, sh.Update)
		rctx.Effect(func(context.Context) error {
			off()
			cancel()
			return nil
		})
		return nil
	},
})

// ActiveTabProvider reports the currently focused tab for editor:save.
type ActiveTabProvider interface {
	ActiveTab() (tabtypes.Info, bool)
}

// Register adds the text tab type until off is called.
func Register(ctx context.Context, fs fsplugin.FS, tt *tabtypes.Registry, app *appearance.Appearance, post func(func())) (off func()) {
	return RegisterWithSave(ctx, fs, tt, app, nil, nil, nil, post)
}

// RegisterWithSave adds the text tab type and editor:save (Ctrl S) command.
func RegisterWithSave(ctx context.Context, fs fsplugin.FS, tt *tabtypes.Registry, app *appearance.Appearance, ws ActiveTabProvider, act *actions.Service, sh *shell.Shell, post func(func())) (off func()) {
	l := &textdoc.Loader{Ctx: ctx, FS: fs, Post: post}
	docs := map[int]*textdoc.Doc{}
	doc := func(id int) *textdoc.Doc {
		d, ok := docs[id]
		if !ok {
			d = &textdoc.Doc{}
			docs[id] = d
		}
		return d
	}
	saveActive := func() {
		if ws == nil {
			return
		}
		if info, ok := ws.ActiveTab(); ok {
			if d, exists := docs[info.ID]; exists {
				l.SaveNow(d)
			}
		}
	}
	offTab := tt.Register(tabtypes.TabType{
		ID: ID, Kind: Kind, Priority: tabtypes.Fallback,
		Patterns: []string{"attention-resource://file/**"},
		Body: func(c *ui.Context, p tabtypes.Props) {
			d := doc(p.Info.ID)
			l.Sync(d, p)
			if d.Placeholder(c) {
				return
			}
			d.View(c, p.Info.ID, app.Editor(c.Theme().Dark), app.Settings())
		},
		Status: func(c *ui.Context, p tabtypes.Props) {
			d := doc(p.Info.ID)
			d.StatusControls(c, p.Info.ID, app.Settings())
		},
		Closed: func(id int) {
			l.Close(docs[id])
			delete(docs, id)
		},
		Lines:     func(id int) (int, int, bool) { return docs[id].Lines() },
		Selection: func(id int) (tabtypes.Selection, bool) { return docs[id].Selection() },
	})
	var offCmd func()
	if act != nil {
		offCmd = act.Add(actions.Command{
			ID: "editor:save", Title: "Save file", Keys: "Ctrl S",
			Main: saveActive,
			Run: func(ctx context.Context, _ actions.Args) (string, error) {
				if sh == nil {
					saveActive()
					return "", nil
				}
				return shell.OnMain(ctx, sh, func() (string, error) { saveActive(); return "", nil })
			},
		})
	}
	return func() {
		if offCmd != nil {
			offCmd()
		}
		offTab()
	}
}
