package outline

import (
	"context"
	"testing"
	"time"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

func TestExtractGoSymbols(t *testing.T) {
	src := `package demo

type Config struct {
	Name string
}

type Runner interface {
	Run() error
}

func New() *Config { return nil }

func (c *Config) Save() error { return nil }
`
	got := extractCodeSymbols("/repo/demo.go", src)
	want := []struct {
		heading string
		level   int
		line    int
	}{
		{"struct Config", 1, 2},
		{"interface Runner", 1, 6},
		{"func New", 1, 10},
		{"(*Config) Save", 2, 12},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %d symbols", got, len(want))
	}
	for i, w := range want {
		if got[i].Heading != w.heading || got[i].Level != w.level || got[i].Line != w.line {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], w)
		}
	}
}

func TestExtractRustSymbols(t *testing.T) {
	src := `pub struct Engine {
    id: u32,
}

pub trait Runner {
    fn run(&self);
}

impl Engine {
    pub async fn start(&mut self) {}
}

fn main() {}
`
	got := extractCodeSymbols("/repo/main.rs", src)
	if len(got) != 6 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Heading != "struct Engine" || got[0].Level != 1 {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[2].Heading != "fn run" || got[2].Level != 2 {
		t.Fatalf("got[2] = %+v", got[2])
	}
	if got[3].Heading != "impl Engine" || got[3].Level != 1 {
		t.Fatalf("got[3] = %+v", got[3])
	}
	if got[4].Heading != "fn start" || got[4].Level != 2 {
		t.Fatalf("got[4] = %+v", got[4])
	}
	if got[5].Heading != "fn main" || got[5].Level != 1 {
		t.Fatalf("got[5] = %+v", got[5])
	}
}

func TestExtractPythonSymbols(t *testing.T) {
	src := `class Planner:
    def __init__(self):
        pass

    async def execute(self):
        pass

def main():
    pass
`
	got := extractCodeSymbols("/repo/app.py", src)
	if len(got) != 4 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Heading != "class Planner" || got[0].Level != 1 || got[0].Line != 0 {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[1].Heading != "def __init__" || got[1].Level != 2 || got[1].Line != 1 {
		t.Fatalf("got[1] = %+v", got[1])
	}
	if got[2].Heading != "def execute" || got[2].Level != 2 || got[2].Line != 4 {
		t.Fatalf("got[2] = %+v", got[2])
	}
	if got[3].Heading != "def main" || got[3].Level != 1 || got[3].Line != 7 {
		t.Fatalf("got[3] = %+v", got[3])
	}
}

func TestExtractTSSymbols(t *testing.T) {
	src := `export interface Props {
  title: string;
}

export class Editor {
  render() {
    if (true) {
      return;
    }
  }
}

export async function boot() {}

export const createStore = (x: number) => x + 1;
`
	got := extractCodeSymbols("/repo/editor.ts", src)
	if len(got) != 5 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Heading != "interface Props" || got[1].Heading != "class Editor" ||
		got[2].Heading != "render()" || got[2].Level != 2 ||
		got[3].Heading != "fn boot" || got[4].Heading != "fn createStore" {
		t.Fatalf("unexpected TS symbols: %+v", got)
	}
}

func TestPaneFetchesCodeSymbolsAndRefreshesOnVersionBump(t *testing.T) {
	posts := make(chan func(), 8)
	src := "package main\nfunc alpha() {}\n"
	fs := fsplugin.FS{
		Read: func(context.Context, string, int64) (fsplugin.File, error) {
			return fsplugin.File{Text: src}, nil
		},
	}
	tab := &mutActiveTab{info: tabtypes.Info{ID: 1, Path: "/repo/main.go", Version: 1}}
	p := &Pane{ctx: t.Context(), post: func(fn func()) { posts <- fn }, ws: tab, fs: fs}
	p.sync()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for code outline fetch")
	}
	if len(p.headings) != 1 || p.headings[0].Heading != "func alpha" || p.headings[0].Line != 1 {
		t.Fatalf("headings = %+v", p.headings)
	}

	// File edit bumps Info.Version -> outline refreshes automatically.
	src = "package main\nfunc alpha() {}\nfunc beta() {}\n"
	tab.info.Version = 2
	p.sync()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for refreshed code outline")
	}
	if len(p.headings) != 2 || p.headings[1].Heading != "func beta" {
		t.Fatalf("refreshed headings = %+v", p.headings)
	}
}

type mutActiveTab struct{ info tabtypes.Info }

func (a *mutActiveTab) ActiveTab() (tabtypes.Info, bool) { return a.info, true }
func (a *mutActiveTab) Open(string, *tabtypes.Nav, bool) {}
