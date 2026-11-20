// Package navhistory provides a bounded undo/redo stack for workspace layout
// and navigation history (RFC 0009 Batch 3).
package navhistory

const defaultLimit = 50

// Stack holds past and undone snapshots up to a fixed capacity.
type Stack[T any] struct {
	limit int
	undo  []T
	redo  []T
}

// New creates a Stack retaining at most limit entries (50 when limit <= 0).
func New[T any](limit int) *Stack[T] {
	if limit <= 0 {
		limit = defaultLimit
	}
	return &Stack[T]{limit: limit}
}

// Record pushes before onto the undo stack and clears redo history.
func (s *Stack[T]) Record(before T) {
	if len(s.undo) >= s.limit {
		copy(s.undo, s.undo[1:])
		s.undo = s.undo[:len(s.undo)-1]
	}
	s.undo = append(s.undo, before)
	s.redo = s.redo[:0]
}

// Undo pops the most recent snapshot and records current for Redo.
func (s *Stack[T]) Undo(current T) (T, bool) {
	var zero T
	if len(s.undo) == 0 {
		return zero, false
	}
	last := s.undo[len(s.undo)-1]
	s.undo = s.undo[:len(s.undo)-1]
	if len(s.redo) >= s.limit {
		copy(s.redo, s.redo[1:])
		s.redo = s.redo[:len(s.redo)-1]
	}
	s.redo = append(s.redo, current)
	return last, true
}

// Redo pops the most recently undone snapshot and records current for Undo.
func (s *Stack[T]) Redo(current T) (T, bool) {
	var zero T
	if len(s.redo) == 0 {
		return zero, false
	}
	last := s.redo[len(s.redo)-1]
	s.redo = s.redo[:len(s.redo)-1]
	if len(s.undo) >= s.limit {
		copy(s.undo, s.undo[1:])
		s.undo = s.undo[:len(s.undo)-1]
	}
	s.undo = append(s.undo, current)
	return last, true
}

// CanUndo reports whether Undo has an entry.
func (s *Stack[T]) CanUndo() bool { return len(s.undo) > 0 }

// CanRedo reports whether Redo has an entry.
func (s *Stack[T]) CanRedo() bool { return len(s.redo) > 0 }

// Clear empties both undo and redo stacks.
func (s *Stack[T]) Clear() {
	s.undo = s.undo[:0]
	s.redo = s.redo[:0]
}
