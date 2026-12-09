// Package imageui is the image tab type (RFC 0001 §5.6).
package imageui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arcships/rutis/go/rutis"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/textdoc"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/shell"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

const (
	ID       = "image-ui"
	Kind     = "image"
	MaxBytes = 50 << 20
)

// Plugin registers the image tab type while loaded.
var Plugin = rutis.Define(rutis.Plugin[struct{}]{
	Name:   ID,
	Inject: []string{"shell", "tabTypes", "fs"},
	Apply: func(rctx *rutis.Ctx, _ struct{}) error {
		var sh *shell.Shell
		var tt *tabtypes.Registry
		var fs fsplugin.FS
		if err := rctx.Use("shell", &sh); err != nil {
			return err
		}
		if err := rctx.Use("tabTypes", &tt); err != nil {
			return err
		}
		if err := rctx.Use("fs", &fs); err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		off := Register(ctx, fs, tt, sh.Update)
		rctx.Effect(func(context.Context) error {
			off()
			cancel()
			return nil
		})
		return nil
	},
})

type doc struct {
	img     ui.ImageSource
	err     string
	gone    bool
	loaded  bool
	loading bool
	version int
}

// Register adds the image tab type until off is called.
func Register(ctx context.Context, fs fsplugin.FS, tt *tabtypes.Registry, post func(func())) (off func()) {
	docs := map[int]*doc{}
	load := func(d *doc, p tabtypes.Props) {
		d.loading, d.loaded, d.version = true, true, p.Info.Version
		path := p.Info.Path
		start := time.Now()
		go func() {
			var img ui.ImageSource
			data, err := fs.ReadBytes(ctx, path, MaxBytes)
			if err == nil {
				if strings.EqualFold(filepath.Ext(path), ".svg") {
					img, err = ui.ParseSVG(data)
				} else {
					img, err = ui.DecodeBitmap(data)
				}
			}
			post(func() {
				debugf("tab: loaded %s in %s", path, time.Since(start))
				d.loading = false
				switch {
				case errors.Is(err, os.ErrNotExist):
					d.gone = true
				case err != nil:
					d.err = err.Error()
				default:
					d.err, d.gone, d.img = "", false, img
				}
			})
		}()
	}
	return tt.Register(tabtypes.TabType{
		ID: ID, Kind: Kind, Priority: tabtypes.Builtin,
		Patterns: []string{"*.png", "*.jpg", "*.jpeg", "*.gif", "*.bmp", "*.webp", "*.svg"},
		Body: func(p tabtypes.Props) {
			d, ok := docs[p.Info.ID]
			if !ok {
				d = &doc{}
				docs[p.Info.ID] = d
			}
			if !d.loading && !p.Info.Pending && (!d.loaded || d.version != p.Info.Version) {
				load(d, p)
			}
			switch {
			case d.err != "":
				textdoc.Centered(d.err)
			case d.img == nil && d.gone:
				textdoc.Centered("This file does not exist.")
			case d.img == nil:
				textdoc.Centered("Loading…")
			default:
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Column().Style(s.Padding(16), s.Align(s.Center), s.Justify(s.Center), s.Width(s.Fill)).Children(func() {
						switch img := d.img.(type) {
						case *ui.Bitmap:
							ui.Image(img).Fit(ui.Contain).Style(s.MaxWidth(s.Percent(100)))
						case *ui.SVG:
							ui.Image(img).Fit(ui.Contain).Style(s.MaxWidth(s.Percent(100)))
						}
					})
				})
			}
		},
		Status: func(_ tabtypes.Props) {
			ui.Text("Image").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		},
		Closed: func(id int) { delete(docs, id) },
	})
}

func debugf(format string, a ...any) {
	if os.Getenv("ATTENTION_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "[debug] "+format+"\n", a...)
	}
}
