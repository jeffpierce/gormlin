package skills

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var skippedDirectoryNames = map[string]bool{
	".git": true, "node_modules": true, ".tmp": true, ".local-history": true,
}

type directoryScan struct {
	ctx         context.Context
	visited     map[string]bool
	ancestors   map[string]bool
	skillFiles  map[string]bool
	skills      []Skill
	diagnostics []Diagnostic
}

func scanRoot(ctx context.Context, root string) ([]Skill, []Diagnostic) {
	if root == "" {
		return nil, []Diagnostic{{Path: "", Code: "root_unavailable", Cause: "Configured skill root is empty."}}
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, []Diagnostic{{Path: root, Code: "root_unavailable", Cause: "Configured skill root could not be made absolute."}}
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		cause := "Configured skill root is not a directory."
		if err != nil {
			cause = "Configured skill root is missing or unreadable."
		}
		return nil, []Diagnostic{{Path: absolute, Code: "root_unavailable", Cause: cause}}
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, []Diagnostic{{Path: absolute, Code: "root_unavailable", Cause: "Configured skill root could not be resolved."}}
	}
	scan := directoryScan{ctx: ctx, visited: map[string]bool{}, ancestors: map[string]bool{}, skillFiles: map[string]bool{}}
	scan.walk(filepath.Clean(canonical))
	sort.Slice(scan.skills, func(i, j int) bool { return scan.skills[i].Path < scan.skills[j].Path })
	return scan.skills, scan.diagnostics
}

func (s *directoryScan) walk(path string) {
	if s.ctx.Err() != nil {
		return
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		s.diagnostics = append(s.diagnostics, Diagnostic{Path: absoluteOrOriginal(path), Code: "directory_unavailable", Cause: "Directory could not be resolved."})
		return
	}
	real, err = filepath.Abs(real)
	if err != nil {
		s.diagnostics = append(s.diagnostics, Diagnostic{Path: absoluteOrOriginal(path), Code: "directory_unavailable", Cause: "Directory path could not be canonicalized."})
		return
	}
	key := canonicalKey(real)
	if s.ancestors[key] {
		s.diagnostics = append(s.diagnostics, Diagnostic{Path: real, Code: "directory_cycle", Cause: "Directory symlink points to an ancestor already being scanned."})
		return
	}
	if s.visited[key] {
		s.diagnostics = append(s.diagnostics, Diagnostic{Path: real, Code: "duplicate_directory", Cause: "Directory real path was already scanned under this root."})
		return
	}
	s.visited[key] = true
	s.ancestors[key] = true
	defer delete(s.ancestors, key)
	entries, err := os.ReadDir(path)
	if err != nil {
		s.diagnostics = append(s.diagnostics, Diagnostic{Path: real, Code: "directory_unreadable", Cause: "Directory entries could not be read."})
		return
	}
	for _, entry := range entries {
		if s.ctx.Err() != nil {
			return
		}
		if entry.Name() != "SKILL.md" {
			continue
		}
		candidate := filepath.Join(path, entry.Name())
		resolved, resolveErr := filepath.EvalSymlinks(candidate)
		if resolveErr != nil {
			resolved = absoluteOrOriginal(candidate)
		}
		resolved, _ = filepath.Abs(resolved)
		resolved = filepath.Clean(resolved)
		fileKey := canonicalKey(resolved)
		if s.skillFiles[fileKey] {
			s.diagnostics = append(s.diagnostics, Diagnostic{Path: resolved, Code: "duplicate_skill_file", Cause: "SKILL.md real path was already scanned under this root."})
			return
		}
		s.skillFiles[fileKey] = true
		data, readErr := os.ReadFile(candidate)
		if readErr != nil {
			s.diagnostics = append(s.diagnostics, Diagnostic{Path: resolved, Code: "skill_unreadable", Cause: "SKILL.md could not be read."})
			return
		}
		skill, diagnostics, ok := parseSkill(resolved, filepath.Dir(resolved), data)
		s.diagnostics = append(s.diagnostics, diagnostics...)
		if ok {
			s.skills = append(s.skills, skill)
		}
		return
	}
	for _, entry := range entries {
		if s.ctx.Err() != nil {
			return
		}
		if skippedDirectoryNames[entry.Name()] {
			continue
		}
		child := filepath.Join(path, entry.Name())
		isSymlink := entry.Type()&os.ModeSymlink != 0
		if !entry.IsDir() && !isSymlink {
			continue
		}
		info, statErr := os.Stat(child)
		if statErr != nil {
			s.diagnostics = append(s.diagnostics, Diagnostic{Path: absoluteOrOriginal(child), Code: "directory_unavailable", Cause: "Directory entry could not be inspected."})
			continue
		}
		if info.IsDir() {
			s.walk(child)
		}
	}
}

func absoluteOrOriginal(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return filepath.Clean(absolute)
}

func canonicalKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}
