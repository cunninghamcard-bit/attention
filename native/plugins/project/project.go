// Package project is the project plugin (RFC 0001 §5.7): the mounted roots,
// their file listing for quick open, project search, and the CLI's file
// and folder commands. The mount list persists in the config home.
package project

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arcships/rutis/go/rutis"

	"github.com/cunninghamcard-bit/attention/native/internal/natural"
	"github.com/cunninghamcard-bit/attention/native/internal/paths"
	"github.com/cunninghamcard-bit/attention/native/plugins/actions"
	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

// Walk limits keep quick open and search responsive on a huge mount (the
// default mount is the home directory).
const (
	// MountsChangedEvent is emitted when a mount is added or removed.
	MountsChangedEvent = "project/mounts-changed"

	// NestingNone reports no overlap with existing mounts.
	NestingNone NestingKind = "none"
	// NestingSame reports the directory is already mounted.
	NestingSame NestingKind = "same"
	// NestingChild reports the directory is inside an existing mount.
	NestingChild NestingKind = "child"
	// NestingParent reports the directory contains one or more existing mounts.
	NestingParent NestingKind = "parent"

	maxFiles      = 200_000
	walkBudget    = 3 * time.Second
	maxSearchSize = 2 << 20
	maxLineBytes  = 400
)

var (
	// ErrNestedChild reports that a directory is inside an already mounted project.
	ErrNestedChild = errors.New("directory is already inside a mounted project")
	// ErrNestedParent reports that a directory contains one or more mounted projects.
	ErrNestedParent = errors.New("directory contains existing mounted projects")

	// skipDirs are left out of quick open and search walks (not of the tree).
	skipDirs = map[string]bool{
		".git":         true,
		"node_modules": true,
		"target":       true,
		"dist":         true,
		"build":        true,
		".venv":        true,
		"__pycache__":  true,
	}

	// Palette is the preset project colors (RFC 0003 §5); a mount gets one
	// by its name until the user picks another.
	Palette = []Swatch{
		{"Red", "#e5484d"}, {"Orange", "#f76b15"}, {"Amber", "#e2a336"}, {"Green", "#46a758"},
		{"Teal", "#12a594"}, {"Blue", "#0090ff"}, {"Purple", "#8e4ec6"}, {"Pink", "#d6409f"},
	}

	hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

	// Plugin provides "project".
	Plugin = rutis.Define(rutis.Plugin[Config]{
		Name:   "project",
		Inject: []string{"actions", "fs"},
		Apply: func(ctx *rutis.Ctx, cfg Config) error {
			var (
				act *actions.Service
				fs  fsplugin.FS
			)
			if err := ctx.Use("actions", &act); err != nil {
				return err
			}
			if err := ctx.Use("fs", &fs); err != nil {
				return err
			}
			emitCtx, cancel := context.WithCancel(context.Background())
			svc := New(cfg.Mounts, true, func() { _ = ctx.Emit(emitCtx, MountsChangedEvent) })
			svc.act = act
			svc.fs = fs
			ctx.Provide("project", svc)
			for _, cmd := range svc.commands() {
				off := act.Add(cmd)
				ctx.Effect(func(context.Context) error { off(); return nil })
			}
			ctx.Effect(func(context.Context) error { cancel(); return nil })
			return nil
		},
	})
)

// Mount is one opened root directory.
type Mount struct {
	ID   string `json:"id"`
	Name string `json:"name"` // the display prefix of its files: "<Name>/<rel>"
	Path string `json:"path"` // absolute
	// Color is the project's color, "#rrggbb".
	Color  string `json:"color"`
	Pinned bool   `json:"pinned"`
	Order  int    `json:"order"`
}

// NestingKind classifies how a candidate directory relates to existing mounts.
type NestingKind string

// NestingCheck describes how a candidate directory overlaps existing mounts.
type NestingCheck struct {
	Kind      NestingKind `json:"kind"` // "none", "same", "child", or "parent"
	Parent    Mount       `json:"parent"`
	Contained []Mount     `json:"contained,omitempty"`
}

// MergeResult is returned by MergeMount with the new parent and absorbed mounts.
type MergeResult struct {
	Mount  Mount   `json:"mount"`
	Merged []Mount `json:"merged,omitempty"`
}

// ResolveResult maps a local path to its owning project and relative path.
type ResolveResult struct {
	Mount Mount  `json:"mount"`
	Rel   string `json:"rel"`
	Found bool   `json:"found"`
}

// Swatch is a preset project color.
type Swatch struct {
	Name  string
	Color string // "#rrggbb"
}

// FileRef is one file under a mount.
type FileRef struct {
	Mount string `json:"mount"` // Mount.ID
	Rel   string `json:"rel"`   // slash-separated, relative to the mount
	Path  string `json:"path"`  // absolute
}

// Listing is a walk of every mount's files.
type Listing struct {
	Files []FileRef `json:"files"`
	// Truncated says the walk stopped at its file or time limit.
	Truncated bool `json:"truncated"`
}

// Query is a project search in attention's query language
// (apps/web/search/SearchEngine.ts): words, "quoted phrases", path:,
// file:, tag:, line:(…), section:(…), [property], [property:value], ext:.
type Query struct {
	Text          string `json:"text"`
	CaseSensitive bool   `json:"caseSensitive"`
	// PathPrefix keeps the files whose display path starts with it.
	PathPrefix string `json:"pathPrefix,omitempty"`
	// Limit stops after this many files (0: no limit).
	Limit int `json:"limit"`
}

// Match is one occurrence in a file.
type Match struct {
	Line int    `json:"line"` // 1-based
	Col  int    `json:"col"`  // 1-based, in bytes
	Len  int    `json:"len"`  // bytes matched
	Text string `json:"text"` // the line, trimmed to 400 bytes
}

// FileResult is a file that satisfies the query, with its matches (none
// when the query only filters files, as file:beta).
type FileResult struct {
	Mount   string  `json:"mount"`
	Rel     string  `json:"rel"`
	Path    string  `json:"path"`
	ModTime int64   `json:"modTime"` // Unix nanoseconds, for sorting
	Matches []Match `json:"matches"`
}

// SearchResult is a search's files, sorted by display path naturally.
type SearchResult struct {
	Files     []FileResult `json:"files"`
	Truncated bool         `json:"truncated"`
}

// Project is the client side of the service.
type Project struct {
	Mounts         func(ctx context.Context) ([]Mount, error)
	AddMount       func(ctx context.Context, path string) (Mount, error)
	CheckNesting   func(ctx context.Context, path string) (NestingCheck, error)
	MergeMount     func(ctx context.Context, path string) (MergeResult, error)
	RemoveMount    func(ctx context.Context, id string) error
	RenameMount    func(ctx context.Context, id, name string) error
	SetMountPinned func(ctx context.Context, id string, pinned bool) error
	ReorderMounts  func(ctx context.Context, ids []string) error
	Resolve        func(ctx context.Context, path string) (ResolveResult, error)
	// SetMountColor sets a mount's color, "#rrggbb"; "" puts back its
	// preset.
	SetMountColor func(ctx context.Context, id, color string) error
	Files         func(ctx context.Context) (Listing, error)
	Search        func(ctx context.Context, q Query) (SearchResult, error)
}

// Config is the project row's configuration: the launcher's --mount list.
type Config struct {
	Mounts []string `json:"mounts,omitempty"`
}

// savedMount is one entry of mounts.json.
type savedMount struct {
	Path   string `json:"path"`
	Name   string `json:"name,omitempty"`
	Color  string `json:"color,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

// Service implements the project service.
type Service struct {
	mu          sync.Mutex
	mounts      []Mount
	colors      map[string]string // saved colors by canonical path, for mounts added later
	savedNames  map[string]string // user-renamed display names by canonical path
	savedPinned map[string]bool   // saved pin state by canonical path
	save        bool
	notify      func()
	engine      *Engine
	act         *actions.Service
	fs          fsplugin.FS
}

// New starts from the configured mounts, else the saved list, else the
// home directory.
func New(configured []string, save bool, notify func()) *Service {
	s := &Service{
		save:        save,
		notify:      notify,
		engine:      NewEngine(nil),
		colors:      map[string]string{},
		savedNames:  map[string]string{},
		savedPinned: map[string]bool{},
	}
	saved := loadSaved()
	list := configured
	for _, m := range saved {
		key := canonicalPath(m.Path)
		if m.Color != "" {
			s.colors[key] = m.Color
		}
		if m.Name != "" {
			s.savedNames[key] = m.Name
		}
		if m.Pinned {
			s.savedPinned[key] = true
		}
		if len(configured) == 0 {
			list = append(list, m.Path)
		}
	}
	if len(list) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			list = []string{home}
		}
	}
	for _, p := range list {
		_, _ = s.add(p, false)
	}
	s.persist()
	return s
}

// Mounts lists the mounts in order.
func (s *Service) Mounts(context.Context) ([]Mount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mount(nil), s.mounts...), nil
}

// AddMount mounts a directory (an already mounted one is returned as is).
// Nested child or parent directories return ErrNestedChild or ErrNestedParent.
func (s *Service) AddMount(_ context.Context, path string) (Mount, error) {
	res, err := s.add(path, false)
	if err != nil {
		return Mount{}, err
	}
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return res.Mount, nil
}

// CheckNesting reports whether path overlaps any currently mounted project.
func (s *Service) CheckNesting(_ context.Context, path string) (NestingCheck, error) {
	abs, err := validateDir(path)
	if err != nil {
		return NestingCheck{}, err
	}
	canon := canonicalPath(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkNestingLocked(canon), nil
}

// MergeMount mounts a parent directory and absorbs any existing child mounts
// inside it, preserving pinned state if any absorbed child was pinned.
func (s *Service) MergeMount(_ context.Context, path string) (MergeResult, error) {
	res, err := s.add(path, true)
	if err != nil {
		return MergeResult{}, err
	}
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return res, nil
}

// RemoveMount unmounts by ID.
func (s *Service) RemoveMount(_ context.Context, id string) error {
	s.mu.Lock()
	idx := slices.IndexFunc(s.mounts, func(m Mount) bool { return m.ID == id })
	if idx < 0 {
		s.mu.Unlock()
		return fmt.Errorf("Mount %q not found.", id)
	}
	s.mounts = append(s.mounts[:idx], s.mounts[idx+1:]...)
	s.reindexOrderLocked()
	s.mu.Unlock()
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

// RenameMount changes a mount's display name without touching disk.
func (s *Service) RenameMount(_ context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("Project name cannot be empty.")
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.mounts, func(m Mount) bool { return m.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return fmt.Errorf("Mount %q not found.", id)
	}
	for j, m := range s.mounts {
		if j != i && m.Name == name {
			s.mu.Unlock()
			return fmt.Errorf("Project name %q is already in use.", name)
		}
	}
	s.mounts[i].Name = name
	s.savedNames[canonicalPath(s.mounts[i].Path)] = name
	s.mu.Unlock()
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

// SetMountPinned toggles whether a mount stays pinned in the project list.
func (s *Service) SetMountPinned(_ context.Context, id string, pinned bool) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.mounts, func(m Mount) bool { return m.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return fmt.Errorf("Mount %q not found.", id)
	}
	s.mounts[i].Pinned = pinned
	s.savedPinned[canonicalPath(s.mounts[i].Path)] = pinned
	s.mu.Unlock()
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

// ReorderMounts reorders mounts to match ids; omitted mounts follow in their
// existing relative order.
func (s *Service) ReorderMounts(_ context.Context, ids []string) error {
	s.mu.Lock()
	byID := make(map[string]Mount, len(s.mounts))
	for _, m := range s.mounts {
		byID[m.ID] = m
	}
	seen := make(map[string]bool, len(ids))
	reordered := make([]Mount, 0, len(s.mounts))
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("Mount %q not found.", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		reordered = append(reordered, m)
	}
	for _, m := range s.mounts {
		if !seen[m.ID] {
			reordered = append(reordered, m)
		}
	}
	s.mounts = reordered
	s.reindexOrderLocked()
	s.mu.Unlock()
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

// Resolve maps a local path to its owning mounted project and relative path.
func (s *Service) Resolve(_ context.Context, path string) (ResolveResult, error) {
	if strings.TrimSpace(path) == "" {
		return ResolveResult{}, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ResolveResult{}, err
	}
	canon := canonicalPath(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	var best Mount
	var bestCanon string
	for _, m := range s.mounts {
		mc := canonicalPath(m.Path)
		if canon == mc || isSubpath(mc, canon) {
			if len(mc) > len(bestCanon) {
				best = m
				bestCanon = mc
			}
		}
	}
	if bestCanon == "" {
		return ResolveResult{}, nil
	}
	rel, err := filepath.Rel(bestCanon, canon)
	if err != nil {
		return ResolveResult{}, err
	}
	if rel == "." {
		rel = ""
	}
	return ResolveResult{Mount: best, Rel: filepath.ToSlash(rel), Found: true}, nil
}

// SetMountColor sets a mount's color, "#rrggbb"; "" puts back its preset.
func (s *Service) SetMountColor(_ context.Context, id, color string) error {
	if color != "" && !hexColor.MatchString(color) {
		return fmt.Errorf("Invalid color %q: use #rrggbb.", color)
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.mounts, func(m Mount) bool { return m.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return fmt.Errorf("Mount %q not found.", id)
	}
	m := &s.mounts[i]
	m.Color = cmp.Or(strings.ToLower(color), PresetColor(m.Name))
	s.colors[canonicalPath(m.Path)] = m.Color
	s.mu.Unlock()
	s.persist()
	if s.notify != nil {
		s.notify()
	}
	return nil
}

// Files walks every mount, within maxFiles and walkBudget.
func (s *Service) Files(ctx context.Context) (Listing, error) {
	mounts, _ := s.Mounts(ctx)
	var out Listing
	deadline := time.Now().Add(walkBudget)
	stop := errors.New("stop")
	for _, m := range mounts {
		gi := loadGitignore(m.Path)
		err := filepath.WalkDir(m.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() && p != m.Path {
					return fs.SkipDir // unreadable directory
				}
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := d.Name()
			rel, _ := filepath.Rel(m.Path, p)
			relSlash := filepath.ToSlash(rel)
			if d.IsDir() {
				if p != m.Path && (fsplugin.Excluded[name] || skipDirs[name] || gi.ignored(relSlash, true)) {
					return fs.SkipDir
				}
				return nil
			}
			if fsplugin.Excluded[name] || !d.Type().IsRegular() || gi.ignored(relSlash, false) {
				return nil
			}
			if len(out.Files) >= maxFiles || time.Now().After(deadline) {
				out.Truncated = true
				return stop
			}
			out.Files = append(out.Files, FileRef{Mount: m.ID, Rel: relSlash, Path: p})
			return nil
		})
		if errors.Is(err, stop) {
			break
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// Search runs attention's search engine over the mounts' files.
func (s *Service) Search(ctx context.Context, q Query) (SearchResult, error) {
	var res SearchResult
	listing, err := s.Files(ctx)
	if err != nil {
		return res, err
	}
	res.Truncated = listing.Truncated
	display := func(f FileRef) string {
		if m, ok := s.mountByID(f.Mount); ok {
			return Display(m, f.Rel)
		}
		return f.Rel
	}
	res.Files, err = s.engine.Search(ctx, listing.Files, display, q)
	if q.Limit > 0 && len(res.Files) >= q.Limit {
		res.Truncated = true
	}
	return res, err
}

func (s *Service) persist() {
	if !s.save {
		return
	}
	s.mu.Lock()
	list := make([]savedMount, len(s.mounts))
	for i, m := range s.mounts {
		list[i] = savedMount{
			Path:   m.Path,
			Name:   s.savedNames[canonicalPath(m.Path)],
			Color:  m.Color,
			Pinned: m.Pinned,
		}
	}
	s.mu.Unlock()
	data, _ := json.MarshalIndent(map[string]any{"mounts": list}, "", "  ")
	_ = paths.WriteFileAtomic(paths.MountsPath(), data)
}

// add appends a mount unless its path is already mounted; s.mu is not held.
func (s *Service) add(path string, allowMerge bool) (MergeResult, error) {
	abs, err := validateDir(path)
	if err != nil {
		return MergeResult{}, err
	}
	canon := canonicalPath(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	chk := s.checkNestingLocked(canon)
	switch chk.Kind {
	case NestingSame:
		return MergeResult{Mount: chk.Parent}, nil
	case NestingChild:
		return MergeResult{}, fmt.Errorf("%w: %s is inside %q", ErrNestedChild, abs, chk.Parent.Name)
	case NestingParent:
		if !allowMerge {
			names := make([]string, len(chk.Contained))
			for i, m := range chk.Contained {
				names[i] = m.Name
			}
			return MergeResult{}, fmt.Errorf("%w: %s contains %s", ErrNestedParent, abs, strings.Join(names, ", "))
		}
	}
	var merged []Mount
	pinned := s.savedPinned[canon]
	if chk.Kind == NestingParent {
		merged = chk.Contained
		absorbed := make(map[string]bool, len(merged))
		for _, m := range merged {
			absorbed[m.ID] = true
			if m.Pinned {
				pinned = true
			}
		}
		kept := s.mounts[:0]
		for _, m := range s.mounts {
			if !absorbed[m.ID] {
				kept = append(kept, m)
			}
		}
		s.mounts = kept
	}
	name := s.assignNameLocked(abs, canon)
	id := s.uniqueIDLocked(name)
	color := s.colors[canon]
	if !hexColor.MatchString(color) {
		color = PresetColor(name)
	}
	m := Mount{
		ID:     id,
		Name:   name,
		Path:   abs,
		Color:  color,
		Pinned: pinned,
		Order:  len(s.mounts),
	}
	s.mounts = append(s.mounts, m)
	s.reindexOrderLocked()
	m.Order = len(s.mounts) - 1
	return MergeResult{Mount: m, Merged: merged}, nil
}

func (s *Service) checkNestingLocked(canon string) NestingCheck {
	var contained []Mount
	for _, m := range s.mounts {
		mc := canonicalPath(m.Path)
		switch {
		case canon == mc:
			return NestingCheck{Kind: NestingSame, Parent: m}
		case isSubpath(mc, canon):
			return NestingCheck{Kind: NestingChild, Parent: m}
		case isSubpath(canon, mc):
			contained = append(contained, m)
		}
	}
	if len(contained) > 0 {
		return NestingCheck{Kind: NestingParent, Contained: contained}
	}
	return NestingCheck{Kind: NestingNone}
}

func (s *Service) assignNameLocked(abs, canon string) string {
	if saved := strings.TrimSpace(s.savedNames[canon]); saved != "" && !s.nameTaken(saved) {
		return saved
	}
	base := defaultBaseName(abs, canon)
	if !s.nameTaken(base) {
		return base
	}
	// Disambiguate colliding unnamed mounts with parent directory segments.
	if idx := slices.IndexFunc(s.mounts, func(m Mount) bool { return m.Name == base }); idx >= 0 {
		existingCanon := canonicalPath(s.mounts[idx].Path)
		if s.savedNames[existingCanon] == "" {
			oldQ, newQ := disambiguateParents(s.mounts[idx].Path, abs)
			if oldQ != "" {
				candidate := fmt.Sprintf("%s (%s)", base, oldQ)
				if !s.nameTaken(candidate) {
					s.mounts[idx].Name = candidate
				}
			}
			if newQ != "" {
				candidate := fmt.Sprintf("%s (%s)", base, newQ)
				if !s.nameTaken(candidate) {
					return candidate
				}
			}
		}
	}
	if parent := parentQualifier(abs, 1); parent != "" {
		candidate := fmt.Sprintf("%s (%s)", base, parent)
		if !s.nameTaken(candidate) {
			return candidate
		}
	}
	name, n := base, 2
	for s.nameTaken(name) {
		name = base + "-" + strconv.Itoa(n)
		n++
	}
	return name
}

func (s *Service) uniqueIDLocked(base string) string {
	id, n := base, 2
	for s.idTaken(id) {
		id = base + "-" + strconv.Itoa(n)
		n++
	}
	return id
}

func (s *Service) idTaken(id string) bool {
	return slices.ContainsFunc(s.mounts, func(m Mount) bool { return m.ID == id })
}

func (s *Service) reindexOrderLocked() {
	for i := range s.mounts {
		s.mounts[i].Order = i
	}
}

func (s *Service) nameTaken(name string) bool {
	return slices.ContainsFunc(s.mounts, func(m Mount) bool { return m.Name == name })
}

func (s *Service) mountByID(id string) (Mount, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.mounts {
		if m.ID == id {
			return m, true
		}
	}
	return Mount{}, false
}

// commands are the CLI's files, mounts, mount, and the file commands.
func (s *Service) commands() []actions.Command {
	return append([]actions.Command{
		{ID: "files", CLI: true, Run: func(ctx context.Context, a actions.Args) (string, error) {
			listing, err := s.Files(ctx)
			if err != nil {
				return "", err
			}
			if listing.Truncated {
				// An agent must not take a partial list for the whole.
				return "", fmt.Errorf("The file listing stopped at its limit (%d files or %s); mount a narrower folder.", maxFiles, walkBudget)
			}
			folder := a.Params["folder"]
			if folder != "" && !strings.HasSuffix(folder, "/") {
				folder += "/"
			}
			ext := strings.TrimPrefix(a.Params["ext"], ".")
			var out []string
			for _, f := range listing.Files {
				m, ok := s.mountByID(f.Mount)
				if !ok {
					continue
				}
				p := Display(m, f.Rel)
				if folder != "" && !strings.HasPrefix(p, folder) {
					continue
				}
				if ext != "" && strings.TrimPrefix(filepath.Ext(p), ".") != ext {
					continue
				}
				out = append(out, p)
			}
			if a.Has("total") {
				return strconv.Itoa(len(out)), nil
			}
			sort.SliceStable(out, func(i, j int) bool { return natural.Less(out[i], out[j]) })
			return strings.Join(out, "\n"), nil
		}},
		{ID: "mounts", CLI: true, Run: func(ctx context.Context, a actions.Args) (string, error) {
			mounts, _ := s.Mounts(ctx)
			if a.Has("total") {
				return strconv.Itoa(len(mounts)), nil
			}
			lines := make([]string, len(mounts))
			for i, m := range mounts {
				lines[i] = m.Name
				if a.Has("verbose") {
					lines[i] += "\t" + m.Path
				}
			}
			return strings.Join(lines, "\n"), nil
		}},
		{ID: "mount", CLI: true, Run: func(ctx context.Context, a actions.Args) (string, error) {
			p := a.Params["path"]
			if p == "" {
				return "", fmt.Errorf("Missing required parameter: path=<dir>")
			}
			if !filepath.IsAbs(p) && a.Cwd != "" {
				p = filepath.Join(a.Cwd, p)
			}
			m, err := s.AddMount(ctx, p)
			if err != nil {
				return "", err
			}
			return "Mounted: " + m.Name + "\t" + m.Path, nil
		}},
	}, append(s.fileCommands(), s.searchCommands()...)...)
}

// Display is how the CLI and quick open show a file: "<mount name>/<rel>".
func Display(m Mount, rel string) string { return m.Name + "/" + rel }

// PresetColor is the preset color a project named name gets.
func PresetColor(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return Palette[h.Sum32()%uint32(len(Palette))].Color
}

// loadSaved reads mounts.json: a list of {path, name, color, pinned}, or of
// bare paths as before project metadata.
func loadSaved() []savedMount {
	data, err := os.ReadFile(paths.MountsPath())
	if err != nil {
		return nil
	}
	var saved struct {
		Mounts []json.RawMessage `json:"mounts"`
	}
	if json.Unmarshal(data, &saved) != nil {
		return nil
	}
	var out []savedMount
	for _, raw := range saved.Mounts {
		var m savedMount
		if json.Unmarshal(raw, &m.Path) != nil && json.Unmarshal(raw, &m) != nil {
			continue
		}
		if st, err := os.Stat(m.Path); err == nil && st.IsDir() {
			out = append(out, m)
		}
	}
	return out
}

func validateDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	st, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

// canonicalPath resolves symlinks on path (or its deepest existing ancestor) so
// equality, nesting, and Resolve checks cannot be bypassed by symlinked roots.
func canonicalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	// Walk up until an existing ancestor resolves, then reattach the tail.
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			slices.Reverse(tail)
			parts := append([]string{filepath.Clean(resolved)}, tail...)
			return filepath.Join(parts...)
		}
	}
}

// isSubpath reports whether target is strictly inside dir.
func isSubpath(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func defaultBaseName(abs, canon string) string {
	if home, err := os.UserHomeDir(); err == nil && canonicalPath(home) == canon {
		return "Home"
	}
	return filepath.Base(abs)
}

func disambiguateParents(pathA, pathB string) (string, string) {
	for depth := 1; depth <= 6; depth++ {
		qa := parentQualifier(pathA, depth)
		qb := parentQualifier(pathB, depth)
		if qa != "" && qb != "" && qa != qb {
			return qa, qb
		}
	}
	return parentQualifier(pathA, 1), parentQualifier(pathB, 1)
}

func parentQualifier(p string, depth int) string {
	var parts []string
	cur := filepath.Dir(filepath.Clean(p))
	for range depth {
		base := filepath.Base(cur)
		if base == "" || base == "." || base == string(filepath.Separator) {
			break
		}
		parts = append(parts, base)
		next := filepath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
	slices.Reverse(parts)
	return strings.Join(parts, "/")
}
