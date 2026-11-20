package project

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

type ignoreRule struct {
	pattern  string
	negated  bool
	dirOnly  bool
	anchored bool
	hasSlash bool
}

func (r ignoreRule) matches(rel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if r.anchored || r.hasSlash {
		return matchGlob(r.pattern, rel)
	}
	if matchGlob(r.pattern, path.Base(rel)) {
		return true
	}
	// A non-anchored directory rule also ignores files inside matching dirs.
	if !r.dirOnly {
		for seg := range strings.SplitSeq(rel, "/") {
			if matchGlob(r.pattern, seg) {
				return true
			}
		}
	}
	return false
}

// gitignore evaluates root-level .gitignore rules for a mounted project.
type gitignore struct {
	rules []ignoreRule
}

// ignored reports whether slash-separated relative path rel is ignored.
func (g *gitignore) ignored(rel string, isDir bool) bool {
	if g == nil || rel == "" || rel == "." {
		return false
	}
	ignored := false
	for _, r := range g.rules {
		if r.matches(rel, isDir) {
			ignored = !r.negated
		}
	}
	return ignored
}

func loadGitignore(root string) *gitignore {
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return nil
	}
	return parseGitignore(string(data))
}

func parseGitignore(content string) *gitignore {
	var rules []ignoreRule
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		var r ignoreRule
		if strings.HasPrefix(trimmed, "!") {
			r.negated = true
			trimmed = trimmed[1:]
		}
		if strings.HasSuffix(trimmed, "/") {
			r.dirOnly = true
			trimmed = strings.TrimSuffix(trimmed, "/")
		}
		if strings.HasPrefix(trimmed, "/") {
			r.anchored = true
			trimmed = strings.TrimPrefix(trimmed, "/")
		}
		if trimmed == "" {
			continue
		}
		r.pattern = trimmed
		r.hasSlash = strings.Contains(trimmed, "/")
		rules = append(rules, r)
	}
	if len(rules) == 0 {
		return nil
	}
	return &gitignore{rules: rules}
}

func matchGlob(pattern, target string) bool {
	if strings.Contains(pattern, "**") {
		return matchDoubleStar(pattern, target)
	}
	ok, err := path.Match(pattern, target)
	return err == nil && ok
}

func matchDoubleStar(pattern, target string) bool {
	if suffix, ok := strings.CutPrefix(pattern, "**/"); ok {
		if matchGlob(suffix, target) {
			return true
		}
		for i := 0; i < len(target); i++ {
			if target[i] == '/' && matchGlob(suffix, target[i+1:]) {
				return true
			}
		}
		return false
	}
	if prefix, ok := strings.CutSuffix(pattern, "/**"); ok {
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}
	if pre, suf, ok := strings.Cut(pattern, "/**/"); ok {
		if matchGlob(pre+"/"+suf, target) {
			return true
		}
		if strings.HasPrefix(target, pre+"/") {
			rest := target[len(pre)+1:]
			for i := 0; i < len(rest); i++ {
				if rest[i] == '/' && matchGlob(suf, rest[i+1:]) {
					return true
				}
			}
		}
		return false
	}
	ok, err := path.Match(pattern, target)
	return err == nil && ok
}
