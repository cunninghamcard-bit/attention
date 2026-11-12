package folderpage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"golang.org/x/image/draw"

	"github.com/cunninghamcard-bit/attention/native/internal/textdoc"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

const (
	// headBytes is the most of a file a card reads (RFC 0006 §6.5).
	headBytes = 64 << 10
	// noteBytes is how much of a note a card lays out, more than its sheet
	// shows; codeLines how many lines of other text.
	noteBytes = 3 << 10
	codeLines = 30
	// imageBytes and imagePixels bound an image a card decodes, which takes
	// the whole file; thumbSize is the longest side of what it keeps.
	imageBytes  = 16 << 20
	imagePixels = 32 << 20
	thumbSize   = 512
	// maxPreviewBytes is about the most the previews hold beyond those the
	// last build shows; maxQueued is how many previews wait to be read.
	maxPreviewBytes = 32 << 20
	maxQueued       = 64
	// sniff is how much of a file tells it is binary, as fs.Read's.
	sniff = 8000
)

var (
	bitmapExts   = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true, ".webp": true}
	markdownExts = map[string]bool{".md": true, ".markdown": true, ".mdx": true}
)

// previewKey names a preview: a file at a modification time.
type previewKey struct {
	path string
	mod  int64
}

// preview is what a card shows of an entry: text holds the Markdown its
// sheet lays out (a note's start, or a file's first lines as a fenced
// block), summary the line under its name, a folder's count and names its
// entries; bytes is about what it holds, used the last build to show it.
type preview struct {
	text    string
	summary string
	img     ui.ImageSource
	count   int
	names   []string
	bytes   int
	used    int
}

// waiting is an entry whose preview waits to be read, and the build of the
// cards that asked for it last.
type waiting struct {
	e     fsplugin.Entry
	build int
}

// previews are the cards' previews by path and modification time, read one
// at a time off the main thread: first those the last build of the cards
// asked for, in the order they were first asked for. Every field is the
// main thread's.
type previews struct {
	ctx    context.Context
	fs     fsplugin.FS
	post   func(func())
	cache  map[previewKey]*preview
	held   int
	queue  []waiting
	queued map[previewKey]bool
	build  int
	at     time.Time
	busy   bool
}

func newPreviews(ctx context.Context, fs fsplugin.FS, post func(func())) *previews {
	return &previews{ctx: ctx, fs: fs, post: post, cache: map[previewKey]*preview{}, queued: map[previewKey]bool{}}
}

// begin starts a build of the cards, unless a page's began at the same frame.
func (pv *previews) begin(now time.Time) {
	if !now.Equal(pv.at) {
		pv.at = now
		pv.build++
	}
}

// get is e's preview, nil until it is read, which get asks for. Of those
// waiting, the one asked for longest ago goes when too many wait.
func (pv *previews) get(e fsplugin.Entry) *preview {
	k := keyOf(e)
	if p, ok := pv.cache[k]; ok {
		p.used = pv.build
		return p
	}
	if i := slices.IndexFunc(pv.queue, func(w waiting) bool { return keyOf(w.e) == k }); i >= 0 {
		pv.queue[i].build = pv.build
		return nil
	}
	if pv.queued[k] {
		return nil
	}
	pv.queued[k] = true
	pv.queue = append(pv.queue, waiting{e, pv.build})
	if len(pv.queue) > maxQueued {
		i := pv.pick(false)
		delete(pv.queued, keyOf(pv.queue[i].e))
		pv.queue = slices.Delete(pv.queue, i, i+1)
	}
	pv.next()
	return nil
}

// next reads the preview the last build asked for first, unless one is
// being read.
func (pv *previews) next() {
	if pv.busy || len(pv.queue) == 0 {
		return
	}
	i := pv.pick(true)
	e := pv.queue[i].e
	pv.queue = slices.Delete(pv.queue, i, i+1)
	pv.busy = true
	go func() {
		start := time.Now()
		p := weigh(pv.read(e))
		pv.post(func() {
			debugf("folder: previewed %s in %s", e.Path, time.Since(start))
			k := keyOf(e)
			delete(pv.queued, k)
			pv.busy = false
			p.used = pv.build
			pv.cache[k] = p
			pv.held += p.bytes
			pv.evict()
			pv.next()
		})
	}()
}

// pick is the first waiting entry of the latest build to ask for one, or of
// the earliest unless latest.
func (pv *previews) pick(latest bool) int {
	i := 0
	for j, w := range pv.queue {
		if b := pv.queue[i].build; latest && w.build > b || !latest && w.build < b {
			i = j
		}
	}
	return i
}

func (pv *previews) evict() {
	for pv.held > maxPreviewBytes {
		var old previewKey
		oldest := pv.build
		for k, p := range pv.cache {
			if p.used < oldest {
				old, oldest = k, p.used
			}
		}
		if oldest == pv.build {
			return
		}
		pv.held -= pv.cache[old].bytes
		delete(pv.cache, old)
	}
}

// read reads e's preview: at most headBytes of a text file, a folder's
// listing, an image whole.
func (pv *previews) read(e fsplugin.Entry) *preview {
	if e.Dir {
		es, err := pv.fs.List(pv.ctx, e.Path)
		if err != nil {
			return &preview{}
		}
		p := &preview{count: len(es)}
		for _, f := range es[:min(len(es), 4)] {
			p.names = append(p.names, f.Name)
		}
		return p
	}
	ext := strings.ToLower(filepath.Ext(e.Name))
	if ext == ".svg" || bitmapExts[ext] {
		return pv.image(e, ext == ".svg")
	}
	data, err := pv.fs.ReadHead(pv.ctx, e.Path, headBytes)
	if err != nil || bytes.IndexByte(data[:min(len(data), sniff)], 0) >= 0 {
		return &preview{summary: textdoc.Size(e.Size)}
	}
	text := strings.ToValidUTF8(string(data), "")
	switch {
	case strings.TrimSpace(text) == "":
		return &preview{summary: "Empty"}
	case markdownExts[ext]:
		return &preview{text: noteStart(text), summary: noteSummary(text)}
	}
	return &preview{text: codeStart(e.Name, text), summary: firstLine(text)}
}

// image reads an image: an SVG as it is, a bitmap shrunk to thumbSize.
func (pv *previews) image(e fsplugin.Entry, svg bool) *preview {
	data, err := pv.fs.ReadBytes(pv.ctx, e.Path, imageBytes)
	if err != nil {
		return &preview{summary: textdoc.Size(e.Size)}
	}
	if svg {
		img, err := ui.ParseSVG(data)
		if err != nil {
			return &preview{summary: textdoc.Size(e.Size)}
		}
		return &preview{img: img, summary: textdoc.Size(e.Size), bytes: len(data)}
	}
	img, size, err := thumbnail(data)
	if err != nil {
		return &preview{summary: textdoc.Size(e.Size)}
	}
	w, h := ui.ImageSize(img)
	return &preview{img: img, summary: fmt.Sprintf("%d × %d", size.X, size.Y), bytes: 4 * int(w) * int(h)}
}

func keyOf(e fsplugin.Entry) previewKey { return previewKey{e.Path, e.ModTime} }

func weigh(p *preview) *preview {
	p.bytes += len(p.text) + len(p.summary)
	for _, n := range p.names {
		p.bytes += len(n)
	}
	return p
}

// thumbnail decodes a bitmap no larger than imagePixels and shrinks it to
// thumbSize on its longest side; size is its own.
func thumbnail(data []byte) (img ui.ImageSource, size image.Point, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, size, err
	}
	size = image.Pt(cfg.Width, cfg.Height)
	if size.X*size.Y > imagePixels {
		return nil, size, fmt.Errorf("a %d×%d image is too large to preview", size.X, size.Y)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, size, err
	}
	long := max(size.X, size.Y)
	if long <= thumbSize {
		return ui.NewBitmap(src), size, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, size.X*thumbSize/long), max(1, size.Y*thumbSize/long)))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return ui.NewBitmap(dst), size, nil
}

// noteStart is the part of a note a card lays out: without its front
// matter, cut at a line.
func noteStart(s string) string {
	s = body(s)
	if len(s) <= noteBytes {
		return s
	}
	cut := strings.LastIndexByte(s[:noteBytes], '\n')
	if cut <= 0 {
		cut = noteBytes
	}
	return strings.ToValidUTF8(s[:cut], "")
}

// noteSummary is a note's line under its name: its first heading, else its
// first line.
func noteSummary(s string) string {
	s = body(s)
	for line := range strings.Lines(s) {
		t := strings.TrimSpace(line)
		if h := strings.TrimLeft(t, "#"); h != t && strings.HasPrefix(h, " ") {
			return strings.TrimSpace(h)
		}
	}
	return firstLine(s)
}

// body is a note without its YAML front matter.
func body(s string) string {
	rest, ok := strings.CutPrefix(s, "---\n")
	if !ok {
		return s
	}
	for i := 0; i < len(rest); {
		line, _, _ := strings.Cut(rest[i:], "\n")
		next := i + len(line) + 1
		if strings.TrimRight(line, " \r") == "---" {
			return rest[min(next, len(rest)):]
		}
		i = next
	}
	return s
}

func firstLine(s string) string {
	for line := range strings.Lines(s) {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// codeStart is a file's first codeLines lines as a fenced block in its
// language, so that the card highlights them; the fence is longer than any
// run of backticks in them.
func codeStart(name, s string) string {
	var b strings.Builder
	n := 0
	for line := range strings.Lines(s) {
		if n == codeLines {
			break
		}
		b.WriteString(line)
		n++
	}
	code := strings.TrimRight(b.String(), "\r\n")
	run, longest := 0, 0
	for i := range len(code) {
		if code[i] != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", max(3, longest+1))
	lang := ""
	if l := editor.LanguageFor(name); l != nil {
		lang = strings.ToLower(l.Name)
	}
	return fence + lang + "\n" + code + "\n" + fence + "\n"
}
