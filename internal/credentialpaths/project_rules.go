package credentialpaths

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// addNoWrite lists the places in the project where the operator's rules deny
// any of the file tools' changes. A command's write is not one of them in
// particular, so one denied change closes the place to all.
func addNoWrite(boundary *seam.ProjectReadBoundary, rules []seam.PermissionRule, agent seam.OpaqueID) {
	for _, action := range []string{"write", "edit", "delete", "move"} {
		for _, path := range toolperm.DeniedPaths(rules, toolperm.SubjectChain("fs", action, "", ""), string(agent)) {
			if withinBoundaryPath(boundary.Root, path) {
				path = boundary.Root
			}
			if withinBoundaryPath(path, boundary.Root) && !slices.Contains(boundary.NoWrite, path) {
				boundary.NoWrite = append(boundary.NoWrite, path)
			}
		}
	}
}

// linkInProject is the first link on the way to path that lies in the project,
// or empty. The operating systems close a place by its path. A command that
// points such a link elsewhere would have the next command protect the wrong
// place, and leave the right one open.
//
// targets remembers what each entry leads to, empty for one that is no link:
// most places share their upper folders.
func linkInProject(root, path string, targets map[string]string) string {
	for range 40 { // links, as many as an operating system follows
		current := filepath.VolumeName(path) + string(filepath.Separator)
		names := strings.Split(strings.Trim(path[len(filepath.VolumeName(path)):], string(filepath.Separator)), string(filepath.Separator))
		next := ""
		for i, name := range names {
			entry := filepath.Join(current, name)
			target, seen := targets[entry]
			if !seen {
				target, _ = os.Readlink(entry)
				targets[entry] = target
			}
			if target == "" {
				current = entry
				continue
			}
			if withinBoundaryPath(entry, root) {
				return entry
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(current, target)
			}
			next = filepath.Join(append([]string{target}, names[i+1:]...)...)
			break
		}
		if next == "" {
			return ""
		}
		path = next
	}
	return ""
}
