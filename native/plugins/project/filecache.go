package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

type mountCache struct {
	mount     Mount
	canonRoot string
	gi        *gitignore
	files     map[string]FileRef
	truncated bool
	ready     bool
}

// fileCache keeps an incremental in-memory file listing per mount, updated
// from fs/changed events so Omnibox, Switcher, and Search avoid re-walking
// unchanged mounts on every query (RFC 0009 Batch 3).
type fileCache struct {
	mu     sync.Mutex
	mounts map[string]*mountCache
	walks  int // full mount walks performed, for tests
}

func newFileCache() *fileCache {
	return &fileCache{mounts: map[string]*mountCache{}}
}

// Listing returns all files across mounts, walking only mounts not yet cached.
func (c *fileCache) Listing(ctx context.Context, mounts []Mount) (Listing, error) {
	active := make(map[string]bool, len(mounts))
	for _, m := range mounts {
		active[m.ID] = true
	}
	c.mu.Lock()
	for id := range c.mounts {
		if !active[id] {
			delete(c.mounts, id)
		}
	}
	var toWalk []Mount
	for _, m := range mounts {
		mc, ok := c.mounts[m.ID]
		if !ok || !mc.ready || mc.mount.Path != m.Path {
			toWalk = append(toWalk, m)
		}
	}
	c.mu.Unlock()

	for _, m := range toWalk {
		mc, err := walkMount(ctx, m)
		if err != nil {
			return Listing{}, err
		}
		c.mu.Lock()
		c.mounts[m.ID] = mc
		c.walks++
		c.mu.Unlock()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	var out Listing
	for _, m := range mounts {
		mc := c.mounts[m.ID]
		if mc == nil {
			continue
		}
		if mc.truncated {
			out.Truncated = true
		}
		for _, f := range mc.files {
			if len(out.Files) >= maxFiles {
				out.Truncated = true
				return out, nil
			}
			out.Files = append(out.Files, f)
		}
	}
	return out, nil
}

// ApplyBatch incrementally updates cached mounts from an fs/changed batch.
func (c *fileCache) ApplyBatch(b fsplugin.Batch) {
	if len(b.Changes) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ch := range b.Changes {
		if ch.Path == "" {
			continue
		}
		canon := canonicalPath(ch.Path)
		mc := c.matchLocked(canon)
		if mc == nil || !mc.ready {
			continue
		}
		rel, err := filepath.Rel(mc.canonRoot, canon)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == ".gitignore" {
			mc.ready = false
			continue
		}
		c.applyChangeLocked(mc, ch.Path, relSlash)
	}
}

// Drop removes cached state for mount id.
func (c *fileCache) Drop(id string) {
	c.mu.Lock()
	delete(c.mounts, id)
	c.mu.Unlock()
}

// WalkCount returns how many full mount walks have executed (for tests).
func (c *fileCache) WalkCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.walks
}

func (c *fileCache) matchLocked(canon string) *mountCache {
	var best *mountCache
	for _, mc := range c.mounts {
		if canon == mc.canonRoot || isSubpath(mc.canonRoot, canon) {
			if best == nil || len(mc.canonRoot) > len(best.canonRoot) {
				best = mc
			}
		}
	}
	return best
}

func (c *fileCache) applyChangeLocked(mc *mountCache, absPath, relSlash string) {
	st, err := os.Lstat(absPath)
	if err != nil {
		// Deleted or moved away: drop exact file and any cached children.
		delete(mc.files, relSlash)
		prefix := relSlash + "/"
		for k := range mc.files {
			if strings.HasPrefix(k, prefix) {
				delete(mc.files, k)
			}
		}
		return
	}
	if hasExcludedAncestor(relSlash, mc.gi) {
		delete(mc.files, relSlash)
		return
	}
	if st.IsDir() {
		name := filepath.Base(absPath)
		if fsplugin.Excluded[name] || skipDirs[name] || mc.gi.ignored(relSlash, true) {
			return
		}
		_ = filepath.WalkDir(absPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if d != nil && d.IsDir() && p != absPath {
					return fs.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(mc.mount.Path, p)
			if err != nil {
				return nil
			}
			rs := filepath.ToSlash(rel)
			n := d.Name()
			if d.IsDir() {
				if p != mc.mount.Path && (fsplugin.Excluded[n] || skipDirs[n] || mc.gi.ignored(rs, true)) {
					return fs.SkipDir
				}
				return nil
			}
			if fsplugin.Excluded[n] || !d.Type().IsRegular() || mc.gi.ignored(rs, false) {
				return nil
			}
			mc.files[rs] = FileRef{Mount: mc.mount.ID, Rel: rs, Path: p}
			return nil
		})
		return
	}
	name := filepath.Base(absPath)
	if fsplugin.Excluded[name] || !st.Mode().IsRegular() || mc.gi.ignored(relSlash, false) {
		delete(mc.files, relSlash)
		return
	}
	mc.files[relSlash] = FileRef{Mount: mc.mount.ID, Rel: relSlash, Path: absPath}
}

func walkMount(ctx context.Context, m Mount) (*mountCache, error) {
	gi := loadGitignore(m.Path)
	mc := &mountCache{
		mount:     m,
		canonRoot: canonicalPath(m.Path),
		gi:        gi,
		files:     map[string]FileRef{},
		ready:     true,
	}
	deadline := time.Now().Add(walkBudget)
	stop := errors.New("stop")
	err := filepath.WalkDir(m.Path, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() && p != m.Path {
				return fs.SkipDir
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
		if len(mc.files) >= maxFiles || time.Now().After(deadline) {
			mc.truncated = true
			return stop
		}
		mc.files[relSlash] = FileRef{Mount: m.ID, Rel: relSlash, Path: p}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return nil, err
	}
	return mc, nil
}

func hasExcludedAncestor(relSlash string, gi *gitignore) bool {
	parts := strings.Split(relSlash, "/")
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		if fsplugin.Excluded[seg] || skipDirs[seg] {
			return true
		}
		prefix := strings.Join(parts[:i+1], "/")
		if gi.ignored(prefix, true) {
			return true
		}
	}
	return false
}
