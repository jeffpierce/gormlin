package credentialpaths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// ProjectBoundary resolves the workspace, added folders and the enrolled
// credential locations from the same authority used for file reads. A shell
// cannot raise a per-read approval, so only Always Allow rules add a folder.
func ProjectBoundary(root string, rules []seam.PermissionRule, agent seam.OpaqueID, sources Sources) (*seam.ProjectReadBoundary, error) {
	root, err := localRoot(root)
	if err != nil {
		return nil, fmt.Errorf("project root: %w", err)
	}
	boundary := &seam.ProjectReadBoundary{Root: root}
	subjects := toolperm.SubjectChain("fs", "read", "", "")
	for _, folder := range toolperm.AddedFolders(rules, subjects, string(agent), false) {
		resolved, err := localRoot(folder.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("added folder: %w", err)
		}
		boundary.Added = append(boundary.Added, resolved)
	}
	locations, err := Locations(sources)
	if err != nil {
		return nil, fmt.Errorf("list enrolled credential locations: %w", err)
	}
	for _, location := range locations {
		if !filepath.IsAbs(location.Path) {
			continue
		}
		location.Path = filepath.Clean(location.Path)
		boundary.Denied = append(boundary.Denied, seam.ProjectDeniedPath{Path: location.Path, Class: location.Class})
		if resolved, err := filepath.EvalSymlinks(location.Path); err == nil && resolved != location.Path {
			boundary.Denied = append(boundary.Denied, seam.ProjectDeniedPath{Path: resolved, Class: location.Class})
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("resolve %s path: %w", location.Class, err)
		}
	}
	for _, denied := range boundary.Denied {
		if withinBoundaryPath(boundary.Root, denied.Path) {
			return nil, fmt.Errorf("project root is inside a protected %s location", denied.Class)
		}
	}
	var allowed []string
	for _, added := range boundary.Added {
		refused := false
		for _, denied := range boundary.Denied {
			if withinBoundaryPath(added, denied.Path) {
				refused = true
				break
			}
		}
		if !refused && !withinBoundaryPath(added, boundary.Root) {
			allowed = append(allowed, added)
		}
	}
	boundary.Added = allowed
	return boundary, nil
}

func withinBoundaryPath(path, root string) bool {
	rel, err := filepath.Rel(strings.ToLower(root), strings.ToLower(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func localRoot(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("expected an absolute path")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("expected a directory")
	}
	return real, nil
}
