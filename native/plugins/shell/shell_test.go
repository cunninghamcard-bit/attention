package shell

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestAHiddenWindowStaysOffTheDesktop(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		s := New()
		s.hidden = hidden
		ran := false
		if got := s.attend(func(*mygo.Window) { ran = true }); got == hidden || ran == hidden {
			t.Errorf("hidden=%v: attend reported %v and ran its action: %v", hidden, got, ran)
		}
		if got := s.Show(); got == hidden {
			t.Errorf("hidden=%v: Show reported %v", hidden, got)
		}
		s.Focus()
	}
	s := New()
	s.hidden = true
	if paths, err := s.OpenDialog(mygo.OpenDialogOptions{Directory: true}); err == nil || paths != nil {
		t.Errorf("a hidden window opened a dialog: %v, %v", paths, err)
	}
}
