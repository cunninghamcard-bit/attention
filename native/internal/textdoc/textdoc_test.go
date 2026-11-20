package textdoc

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"github.com/cunninghamcard-bit/attention/native/plugins/appearance"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

func TestDebouncedAutosaveAndSelfWriteSuppression(t *testing.T) {
	var mu sync.Mutex
	disk := "hello world\n"
	writes := 0
	fs := fsplugin.FS{
		Read: func(_ context.Context, _ string, _ int64) (fsplugin.File, error) {
			mu.Lock()
			defer mu.Unlock()
			return fsplugin.File{Text: disk}, nil
		},
		Write: func(_ context.Context, _ string, data []byte) error {
			mu.Lock()
			defer mu.Unlock()
			disk = string(data)
			writes++
			return nil
		},
	}

	posts := make(chan func(), 32)
	drain := func() {
		t.Helper()
		select {
		case fn := <-posts:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for post")
		}
	}

	l := &Loader{
		Ctx:           t.Context(),
		FS:            fs,
		Post:          func(fn func()) { posts <- fn },
		AutosaveDelay: 25 * time.Millisecond,
	}
	d := &Doc{}
	props := tabtypes.Props{Info: tabtypes.Info{ID: 1, Path: "/repo/a.go", Version: 1}}

	l.Sync(d, props)
	drain()
	if d.Ed == nil || d.Ed.ReadOnly {
		t.Fatalf("expected editable editor after load, got Ed=%v ReadOnly=%v", d.Ed != nil, d.Ed != nil && d.Ed.ReadOnly)
	}

	d.Ed.Buffer.Edit(editor.Edit{Start: 5, End: 5, Text: "!"})
	l.Sync(d, props)
	drain()
	drain()

	mu.Lock()
	gotDisk, gotWrites := disk, writes
	mu.Unlock()
	if gotWrites != 1 || gotDisk != "hello! world\n" {
		t.Fatalf("after autosave: writes=%d disk=%q", gotWrites, gotDisk)
	}
	if d.dirty() {
		t.Fatal("doc should be clean after autosave")
	}

	bufVerBefore := d.Ed.Buffer.Version()
	props.Info.Version = 2
	l.Sync(d, props)
	drain()
	if d.Ed.Buffer.Version() != bufVerBefore {
		t.Fatalf("self-write reload was not suppressed: bufVer %d -> %d", bufVerBefore, d.Ed.Buffer.Version())
	}
}

func TestSaveNowAndExternalReload(t *testing.T) {
	var mu sync.Mutex
	disk := "v1\n"
	fs := fsplugin.FS{
		Read: func(_ context.Context, _ string, _ int64) (fsplugin.File, error) {
			mu.Lock()
			defer mu.Unlock()
			return fsplugin.File{Text: disk}, nil
		},
		Write: func(_ context.Context, _ string, data []byte) error {
			mu.Lock()
			defer mu.Unlock()
			disk = string(data)
			return nil
		},
	}

	posts := make(chan func(), 32)
	drain := func() {
		t.Helper()
		select {
		case fn := <-posts:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for post")
		}
	}

	l := &Loader{
		Ctx:           t.Context(),
		FS:            fs,
		Post:          func(fn func()) { posts <- fn },
		AutosaveDelay: 10 * time.Second,
	}
	d := &Doc{}
	props := tabtypes.Props{Info: tabtypes.Info{ID: 1, Path: "/repo/b.go", Version: 1}}
	l.Sync(d, props)
	drain()

	d.Ed.Buffer.Edit(editor.Edit{Start: 0, End: 2, Text: "v2"})
	l.SaveNow(d)
	drain()
	mu.Lock()
	if disk != "v2\n" {
		mu.Unlock()
		t.Fatalf("disk = %q, want v2\\n", disk)
	}
	disk = "v3-external\n"
	mu.Unlock()

	props.Info.Version = 2
	l.Sync(d, props)
	drain()
	if got := d.Ed.Buffer.String(); got != "v3-external\n" {
		t.Fatalf("after external reload: got %q, want v3-external\\n", got)
	}
}

func TestStatusControlsState(t *testing.T) {
	d := &Doc{Path: "/repo/main.go"}
	d.setText(fsplugin.File{Text: "package main\n"})
	s := appearance.DefaultSettings()

	if got := d.EffectiveTabSize(s); got != 4 {
		t.Fatalf("default tab size = %d, want 4", got)
	}
	d.CycleTabSize(s)
	if got := d.EffectiveTabSize(s); got != 8 {
		t.Fatalf("after cycle from 4 = %d, want 8", got)
	}
	d.CycleTabSize(s)
	if got := d.EffectiveTabSize(s); got != 2 {
		t.Fatalf("after cycle from 8 = %d, want 2", got)
	}
	d.SetTabSize(0)
	if got := d.EffectiveTabSize(s); got != 4 {
		t.Fatalf("after reset = %d, want 4", got)
	}

	if d.EffectiveWrap(s) {
		t.Fatal("default wrap should be false")
	}
	d.ToggleWrap(s)
	if !d.EffectiveWrap(s) {
		t.Fatal("wrap should be true after toggle")
	}

	d.SetLanguage(nil)
	if d.Ed.Buffer.Language() != nil {
		t.Fatal("language should be nil for Plain Text")
	}
	py := editor.LanguageNamed("python")
	if py == nil {
		t.Fatal("expected python language")
	}
	d.SetLanguage(py)
	if d.Ed.Buffer.Language() != py {
		t.Fatalf("language = %v, want Python", d.Ed.Buffer.Language())
	}
}
