package omnibox

import (
	"testing"

	"github.com/cunninghamcard-bit/attention/native/plugins/slots"
)

func TestPrefixRoutingAndFixedBuckets(t *testing.T) {
	sl := slots.New(func() {})
	var cmdQuery, swQuery string
	sl.RegisterPaletteSource(slots.PaletteSource{
		ID: "tabs",
		Items: func(string) []slots.PaletteItem {
			return []slots.PaletteItem{{Key: "t:1", Label: "tab-1"}}
		},
	})
	sl.RegisterPaletteSource(slots.PaletteSource{
		ID: "switcher",
		Items: func(q string) []slots.PaletteItem {
			swQuery = q
			return []slots.PaletteItem{{Key: "f:1", Label: "file-1"}}
		},
	})
	sl.RegisterPaletteSource(slots.PaletteSource{
		ID: "command-palette",
		Items: func(q string) []slots.PaletteItem {
			cmdQuery = q
			return []slots.PaletteItem{{Key: "c:1", Label: "cmd-1"}}
		},
	})

	// ">" routes exclusively to command-palette with the prefix stripped.
	cmds := items(sl, "> split", false)
	if len(cmds) != 1 || cmds[0].Key != "c:1" || cmdQuery != "split" {
		t.Fatalf("> split = %+v (cmdQuery=%q)", cmds, cmdQuery)
	}

	// "@" routes exclusively to switcher with the full @project query preserved.
	scoped := items(sl, "@octogo main", false)
	if len(scoped) != 1 || scoped[0].Key != "f:1" || swQuery != "@octogo main" {
		t.Fatalf("@octogo main = %+v (swQuery=%q)", scoped, swQuery)
	}

	// Default query preserves fixed bucket order: tabs -> switcher -> commands.
	plain := items(sl, "main", false)
	if len(plain) != 3 || plain[0].Key != "t:1" || plain[1].Key != "f:1" || plain[2].Key != "c:1" {
		t.Fatalf("plain = %+v", plain)
	}
}
