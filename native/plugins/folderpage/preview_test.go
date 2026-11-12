package folderpage

import (
	"fmt"
	"testing"
	"time"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

func TestEvictionKeepsThePreviewsOfEveryPageAFrameShows(t *testing.T) {
	pv := newPreviews(t.Context(), fsplugin.FS{}, func(func()) {})
	now := time.Now()
	for _, page := range []string{"a", "b"} {
		pv.begin(now)
		for i := range 20 {
			e := fsplugin.Entry{Path: fmt.Sprintf("/%s/%d", page, i)}
			pv.cache[keyOf(e)] = &preview{bytes: 1 << 20}
			pv.held += 1 << 20
			pv.get(e)
		}
	}
	pv.evict()
	if len(pv.cache) != 40 {
		t.Fatalf("%d of the 40 previews two pages show are kept", len(pv.cache))
	}
}
