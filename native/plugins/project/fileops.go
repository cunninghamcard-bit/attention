package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	fsplugin "github.com/cunninghamcard-bit/attention/native/plugins/fs"
)

const (
	// PathMovedEvent is emitted after a file or directory is renamed or moved.
	PathMovedEvent = "project/path-moved"
	// PathDeletedEvent is emitted after a file or directory is trashed or deleted.
	PathDeletedEvent = "project/path-deleted"
)

// ErrTargetExists reports that a rename/move destination already exists.
var ErrTargetExists = errors.New("destination path already exists")

// PathMoved is the payload of PathMovedEvent.
type PathMoved struct {
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
	IsDir   bool   `json:"isDir"`
}

// PathDeleted is the payload of PathDeletedEvent.
type PathDeleted struct {
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
}

// MovePath renames or moves src to dst, refusing to silently overwrite an
// existing destination, updating the file cache, and emitting PathMovedEvent.
func (s *Service) MovePath(ctx context.Context, src, dst string) error {
	src = filepath.Clean(src)
	dst = filepath.Clean(dst)
	if src == dst {
		return nil
	}
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	isDir := st.IsDir()
	// Allow case-only renames on case-insensitive filesystems, but block
	// overwriting a distinct existing file or directory.
	if _, statErr := os.Lstat(dst); statErr == nil {
		if !sameFile(src, dst) {
			return fmt.Errorf("%w: %s", ErrTargetExists, dst)
		}
	}
	if s.fs.Rename != nil {
		if err := s.fs.Rename(ctx, src, dst); err != nil {
			return err
		}
	} else if err := os.Rename(src, dst); err != nil {
		return err
	}
	s.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{
		{Path: src, Op: "rename"},
		{Path: dst, Op: "create"},
	}})
	if s.emitMoved != nil {
		s.emitMoved(PathMoved{OldPath: src, NewPath: dst, IsDir: isDir})
	}
	return nil
}

// DeletePath moves path to the system trash by default, or deletes permanently
// when permanent is true, updating the file cache and emitting PathDeletedEvent.
func (s *Service) DeletePath(ctx context.Context, path string, permanent bool) error {
	path = filepath.Clean(path)
	isDir := false
	if st, err := os.Lstat(path); err == nil {
		isDir = st.IsDir()
	}
	if permanent {
		if s.fs.Remove != nil {
			if err := s.fs.Remove(ctx, path); err != nil {
				return err
			}
		} else if err := os.RemoveAll(path); err != nil {
			return err
		}
	} else {
		if s.fs.Trash == nil {
			return errors.New("trash is unavailable")
		}
		if err := s.fs.Trash(ctx, path); err != nil {
			return err
		}
	}
	s.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{{Path: path, Op: "remove"}}})
	if s.emitDeleted != nil {
		s.emitDeleted(PathDeleted{Path: path, IsDir: isDir})
	}
	return nil
}

// DuplicatePath copies regular file src beside itself with a non-colliding
// " copy" suffix.
func (s *Service) DuplicatePath(ctx context.Context, src string) (string, error) {
	src = filepath.Clean(src)
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(src)
	ext := filepath.Ext(src)
	stem := strings.TrimSuffix(filepath.Base(src), ext)
	dst := filepath.Join(dir, stem+" copy"+ext)
	for n := 2; ; n++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = filepath.Join(dir, stem+" copy "+strconv.Itoa(n)+ext)
	}
	if s.fs.Write != nil {
		if err := s.fs.Write(ctx, dst, data); err != nil {
			return "", err
		}
	} else if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	s.ApplyFSBatch(fsplugin.Batch{Changes: []fsplugin.Change{{Path: dst, Op: "create"}}})
	return dst, nil
}

// DecodePathMoved decodes a PathMoved event payload received via rutis.
func DecodePathMoved(raw any) (PathMoved, error) {
	if v, ok := raw.(PathMoved); ok {
		return v, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return PathMoved{}, err
	}
	var out PathMoved
	return out, json.Unmarshal(data, &out)
}

// DecodePathDeleted decodes a PathDeleted event payload received via rutis.
func DecodePathDeleted(raw any) (PathDeleted, error) {
	if v, ok := raw.(PathDeleted); ok {
		return v, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return PathDeleted{}, err
	}
	var out PathDeleted
	return out, json.Unmarshal(data, &out)
}

func sameFile(a, b string) bool {
	sa, errA := os.Lstat(a)
	sb, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}
