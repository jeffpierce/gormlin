package credentialpaths

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// ProjectBoundary resolves the workspace, added paths and the enrolled
// credential locations from the same authority used for file reads. A shell
// cannot raise a per-read approval, so only Always Allow rules add a path.
func ProjectBoundary(root string, rules []seam.PermissionRule, agent seam.OpaqueID, sources Sources) (*seam.ProjectReadBoundary, error) {
	root, info, err := localPath(root)
	if err != nil {
		return nil, fmt.Errorf("project root: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("project root: expected a directory")
	}
	boundary := &seam.ProjectReadBoundary{Root: root, ReadOnly: ProjectReadOnly(root, sources)}
	subjects := toolperm.SubjectChain("fs", "read", "", "")
	for _, grant := range toolperm.AddedFolders(rules, subjects, string(agent), false) {
		resolved, info, err := localPath(grant.Path)
		if err == nil && !info.IsDir() && !info.Mode().IsRegular() {
			err = errors.New("expected a directory or regular file")
		}
		if err != nil {
			slog.Warn("Project read boundary skipped added path", "module", "credentialpaths", "receipt", true,
				"agent", agent, "path", grant.Path, "cause", err)
			continue
		}
		boundary.Added = append(boundary.Added, resolved)
	}
	locations, err := Locations(sources)
	if err != nil {
		return nil, fmt.Errorf("list enrolled credential locations: %w", err)
	}
	// Commands get the operator's Deny rules for folders, as the file tools do.
	for _, path := range toolperm.DeniedPaths(rules, subjects, string(agent)) {
		locations = append(locations, Location{Path: path, Class: seam.ProjectDeniedByRule})
	}
	addNoWrite(boundary, rules, agent)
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
	targets := map[string]string{}
	for _, denied := range boundary.Denied {
		if link := linkInProject(boundary.Root, denied.Path, targets); link != "" && boundary.ReadOnly == nil {
			return nil, fmt.Errorf("the way to a protected %s location goes through %s, a link in the project that a command could point elsewhere; replace the link with a folder, or name the location without it", denied.Class, link)
		}
		if withinBoundaryPath(boundary.Root, denied.Path) {
			if denied.Class == seam.ProjectDeniedByRule {
				return nil, errors.New("one of your rules denies reading the project folder")
			}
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
	addSharedGit(boundary, agent)
	return boundary, nil
}

// addSharedGit lets commands in a linked worktree read the git folder it shares
// with its main repository. File tools do not get it: they have no use for git's
// own files, and a read outside the project can ask the operator.
func addSharedGit(boundary *seam.ProjectReadBoundary, agent seam.OpaqueID) {
	common, link, refused := sharedGitFolder(boundary.Root)
	for _, denied := range boundary.Denied {
		if common != "" && withinBoundaryPath(common, denied.Path) {
			common, refused = "", "common_folder_in_a_protected_location:"+denied.Class
		}
	}
	if refused != "" {
		slog.Warn("Project read boundary gives no access to the git folder the project's .git file names", "module", "credentialpaths", "receipt", true,
			"agent", agent, "project_root", boundary.Root, "cause", refused, "effect", "commands get no folder outside the project for git")
	}
	if common == "" {
		return
	}
	boundary.SharedGit, boundary.SharedGitLink = common, link
	if !slices.Contains(boundary.Added, common) {
		boundary.Added = append(boundary.Added, common)
	}
}

func withinBoundaryPath(path, root string) bool {
	rel, err := filepath.Rel(strings.ToLower(root), strings.ToLower(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func localPath(path string) (string, fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return "", nil, errors.New("expected an absolute path")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(real)
	return real, info, err
}
