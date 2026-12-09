package folderpage

import (
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/cunninghamcard-bit/acard-ui/components/sortabledatatable"
	"github.com/egoist/mygo/ui"

	"github.com/cunninghamcard-bit/attention/native/internal/natural"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
	"github.com/cunninghamcard-bit/attention/native/plugins/tabtypes"
)

const (
	keyName     = "name"
	keyModified = "modified"
	keySize     = "size"
	// keyEntry holds a list row's entry, which no column shows.
	keyEntry = "entry"
)

// TODO(mygo 1.0): ui.GridState is gone: GridView takes items, a key and a cell function; a grid of elements is a Box with s.Columns(…)
// page is one folder tab: its folder's entries as last listed, in the
// cards' order and as the list's rows, and the card chosen.
type page struct {
	dir     string
	version int
	started bool
	loading bool
	listed  bool
	gone    bool
	err     string
	entries []fsplugin.Entry
	// shown are the entries in the cards' order for shownBy, sorted when
	// sortedOK.
	shown    []fsplugin.Entry
	shownBy  sortabledatatable.SortState
	sortedOK bool
	rows     []sortabledatatable.SortableDataTableRow
	grid     ui.GridState
	chosen   int
}

// cards are the entries in the cards' order (RFC 0006 §6.5): README.md
// first, then the folders, then the files, each by s. The card chosen stays
// chosen.
func (pg *page) cards(s sortabledatatable.SortState) []fsplugin.Entry {
	if pg.sortedOK && pg.shownBy == s {
		return pg.shown
	}
	was := ""
	if pg.chosen >= 0 && pg.chosen < len(pg.shown) {
		was = pg.shown[pg.chosen].Path
	}
	pg.shown = slices.Clone(pg.entries)
	slices.SortStableFunc(pg.shown, func(a, b fsplugin.Entry) int { return compareCards(a, b, s) })
	pg.shownBy, pg.sortedOK = s, true
	pg.chosen = slices.IndexFunc(pg.shown, func(e fsplugin.Entry) bool { return e.Path == was })
	return pg.shown
}

// tableRows are the entries as the list's rows, made once per listing.
func (pg *page) tableRows() []sortabledatatable.SortableDataTableRow {
	if pg.rows != nil || len(pg.entries) == 0 {
		return pg.rows
	}
	pg.rows = make([]sortabledatatable.SortableDataTableRow, len(pg.entries))
	for i, e := range pg.entries {
		row := sortabledatatable.SortableDataTableRow{keyName: e.Name, keyModified: time.Unix(0, e.ModTime), keyEntry: e}
		if !e.Dir {
			row[keySize] = e.Size
		}
		pg.rows[i] = row
	}
	return pg.rows
}

// pageOf is tab p's page; it lists the folder again when the tab's Version
// moves.
func (ps *Pages) pageOf(p tabtypes.Props) *page {
	pg, ok := ps.pages[p.Info.ID]
	if !ok {
		pg = &page{dir: p.Info.Path, chosen: -1}
		ps.pages[p.Info.ID] = pg
	}
	if !pg.loading && !p.Info.Pending && (!pg.started || p.Info.Version != pg.version) {
		pg.version = p.Info.Version
		ps.list(pg)
	}
	return pg
}

// list lists pg's folder off the main thread, each entry with its
// modification time, which fs.List leaves out.
func (ps *Pages) list(pg *page) {
	pg.started, pg.loading = true, true
	dir := pg.dir
	start := time.Now()
	go func() {
		es, err := ps.fs.List(ps.ctx, dir)
		for i := range es {
			if st, err := ps.fs.Stat(ps.ctx, es[i].Path); err == nil {
				es[i].ModTime = st.ModTime
			}
		}
		ps.post(func() {
			debugf("folder: listed %s in %s", dir, time.Since(start))
			pg.loading = false
			pg.gone = errors.Is(err, os.ErrNotExist)
			if err != nil {
				pg.err = err.Error()
				return
			}
			pg.listed, pg.err = true, ""
			pg.entries, pg.rows, pg.sortedOK = es, nil, false
		})
	}()
}

func compareCards(a, b fsplugin.Entry, s sortabledatatable.SortState) int {
	if ra, rb := readme(a), readme(b); ra != rb {
		return first(ra)
	}
	if a.Dir != b.Dir {
		return first(a.Dir)
	}
	by := compareNames(a.Name, b.Name)
	switch {
	case s.Key == keyModified:
		by = cmp.Or(cmp.Compare(a.ModTime, b.ModTime), by)
	case s.Key == keySize && !a.Dir:
		by = cmp.Or(cmp.Compare(a.Size, b.Size), by)
	}
	if s.Direction == sortabledatatable.SortDescending {
		return -by
	}
	return by
}

// compareNames orders names as fs.SortEntries does: naturally, without
// case.
func compareNames(a, b string) int {
	switch {
	case natural.Less(a, b):
		return -1
	case natural.Less(b, a):
		return 1
	}
	return strings.Compare(a, b)
}

func readme(e fsplugin.Entry) bool { return !e.Dir && strings.EqualFold(e.Name, "README.md") }

// first is -1 when a goes first, else 1.
func first(a bool) int {
	if a {
		return -1
	}
	return 1
}
