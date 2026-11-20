package ui

import (
	"github.com/egoist/mygo/ui"
)

// MenuItem is one entry of a menu; Separator draws a hairline and ignores
// the other fields.
type MenuItem struct {
	Label     string
	Icon      *ui.SVG
	Checked   bool
	Disabled  bool
	Danger    bool
	Separator bool
	OnClick   func()
}
