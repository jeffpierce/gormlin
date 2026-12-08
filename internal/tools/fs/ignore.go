package fs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Gitignore matching for list and search. Honoring .gitignore is requested
// default behavior; include_ignored:true bypasses it entirely.

// ignoredNotice says in plain words when .gitignore hid something the caller may
// have been looking for, so count:0 is never read as proof of absence
// (gormlin_bugs:81). searched is true for search, false for list. It returns
// empty when nothing relevant was withheld.
func ignoredNotice(o *Omissions, searched bool, count int) string {
	switch {
	case !searched && o.IgnoredMatchCount > 0:
		return fmt.Sprintf("%d file(s) matching the pattern are gitignored and were not listed (see ignored_matches); pass include_ignored:true to include them", o.IgnoredMatchCount)
	case searched && o.Ignored > 0:
		return fmt.Sprintf("%d gitignored entries were not searched; pass include_ignored:true to search them", o.Ignored)
	case !searched && count == 0 && o.Ignored > 0:
		return fmt.Sprintf("0 matches; %d gitignored entries were skipped without being examined; pass include_ignored:true to include them", o.Ignored)
	}
	return ""
}

type ignoreRule struct {
	pattern                   string
	negate, dirOnly, anchored bool
}

type ignoreState struct {
	root  string
	rules map[string][]ignoreRule
	// open opens a .gitignore; at the Project tier it is the read boundary's
	// confirmed open, so a .gitignore that is a link out is not read.
	open func(path string) (*os.File, error)
}

func newIgnoreState(ctx context.Context, root string) *ignoreState {
	root, _ = filepath.Abs(root)
	if info, err := statRead(ctx, root); err == nil && !info.IsDir() {
		root = filepath.Dir(root)
	}
	return &ignoreState{root: filepath.Clean(root), rules: make(map[string][]ignoreRule)}
}

func (s *ignoreState) load(dir string) {
	if _, ok := s.rules[dir]; ok {
		return
	}
	open := s.open
	if open == nil {
		open = os.Open
	}
	file, err := open(filepath.Join(dir, ".gitignore"))
	if err != nil {
		s.rules[dir] = nil
		return
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		s.rules[dir] = nil
		return
	}
	var rules []ignoreRule
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule := ignoreRule{}
		if strings.HasPrefix(line, "!") {
			rule.negate, line = true, line[1:]
		}
		if strings.HasSuffix(line, "/") {
			rule.dirOnly, line = true, strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			rule.anchored, line = true, strings.TrimPrefix(line, "/")
		} else {
			rule.anchored = strings.Contains(line, "/")
		}
		if line != "" {
			rule.pattern = line
			rules = append(rules, rule)
		}
	}
	s.rules[dir] = rules
}

func (s *ignoreState) Ignored(filePath string, isDir bool) bool {
	filePath, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(s.root, filePath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	ignored := false
	for i := 0; i < len(parts); i++ {
		dir := s.root
		if i > 0 {
			dir = filepath.Join(append([]string{s.root}, parts[:i]...)...)
		}
		s.load(dir)
		for _, rule := range s.rules[dir] {
			if rule.dirOnly && !isDir {
				continue
			}
			subject := strings.Join(parts[i:], "/")
			if !rule.anchored && !strings.Contains(rule.pattern, "/") {
				subject = filepath.Base(subject)
			}
			matched, _ := matchGlob(rule.pattern, subject)
			if rule.anchored {
				matched = matchGlobSegments(strings.Split(rule.pattern, "/"), strings.Split(subject, "/"))
			}
			if matched {
				ignored = !rule.negate
			}
		}
	}
	return ignored
}
