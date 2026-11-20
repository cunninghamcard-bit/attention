package navhistory

import "testing"

func TestStackUndoRedoAndLimit(t *testing.T) {
	s := New[string](2)
	if s.CanUndo() || s.CanRedo() {
		t.Fatal("fresh stack should have no undo/redo")
	}

	s.Record("s0")
	s.Record("s1")
	s.Record("s2") // drops s0 due to limit=2

	prev, ok := s.Undo("s3")
	if !ok || prev != "s2" || !s.CanRedo() {
		t.Fatalf("first undo = %q, %v", prev, ok)
	}
	prev, ok = s.Undo("s2")
	if !ok || prev != "s1" || s.CanUndo() {
		t.Fatalf("second undo = %q, %v (canUndo=%v)", prev, ok, s.CanUndo())
	}

	next, ok := s.Redo("s1")
	if !ok || next != "s2" {
		t.Fatalf("first redo = %q, %v", next, ok)
	}
	// Recording a new state clears redo history.
	s.Record("s2")
	if s.CanRedo() {
		t.Fatal("Record should clear redo stack")
	}
}
