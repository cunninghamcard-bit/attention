package workspace

import (
	"slices"
	"strconv"

	"github.com/cunninghamcard-bit/acard-ui/components/undotoast"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// closeToastID is the overlay of the undo toast a tab's close raises.
	closeToastID = "workspace:close-toast"
	// closeToastLift raises the toast from the 12 DIPs the component leaves
	// under it to the design's 20 over the cards' bottom.
	closeToastLift = 8
)

// closeActions is the toast's one kind of removal, for its copy: "Tab
// closed", "2 tabs closed".
var closeActions = []undotoast.UndoAction{{Kind: "close", Label: "Close", Done: "closed"}}

// offerUndo shows the undo toast for a tab just closed onto ws.closed; a
// tab closed while it shows joins its batch.
func (ws *Workspace) offerUndo() {
	ws.closedSeq++
	key := strconv.Itoa(ws.closedSeq)
	ws.closedTabs = append(ws.closedTabs, key)
	ws.closeToast.Remove(key, "")
}

// closeToastView is the undo toast over the bottom of the cards, built
// every frame (its countdown and its confirmation outlive the closes it
// shows): a keyed box, the component's root and its empty list.
func (ws *Workspace) closeToastView() {
	// It is built before the center, whose flush would close a queued tab
	// after the toast had taken its commands for the frame.
	ws.flush()
	b := ws.cardsBox
	itemsSig := ui.NewSignalFunc(ws.closedTabs, func(_, _ []string) bool { return false })
	ui.Column().Key(closeToastID).Style(s.Position(s.Absolute), s.Left(b.X), s.Top(b.Y), s.Width(b.W), s.Height(max(b.H-closeToastLift, 0))).
		PassThrough(true).Children(func() {
		undotoast.UndoToast(itemsSig, undotoast.UndoToastProps[string]{
			GetKey:       func(key string) string { return key },
			Actions:      closeActions,
			Noun:         [2]string{"tab", "tabs"},
			Label:        "Closed tabs",
			Handle:       &ws.closeToast,
			OnUndo:       ws.undoClosed,
			UndoShortcut: new(false),
		}).Style(s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true)
	})
}

// undoClosed is the toast's Undo: Undo close tab once for each tab of the
// batch, the newest on top of ws.closed, when the next frame starts.
func (ws *Workspace) undoClosed(entries []undotoast.UndoEntry[string], done func(error)) {
	ws.later(func() {
		for range entries {
			ws.undoClose()
		}
		ws.closedTabs = slices.DeleteFunc(ws.closedTabs, func(key string) bool {
			return slices.ContainsFunc(entries, func(e undotoast.UndoEntry[string]) bool { return e.Key == key })
		})
		done(nil)
	})
}
