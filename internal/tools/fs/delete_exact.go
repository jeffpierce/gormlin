package fs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type deletePlan struct {
	rawPath, parent, leaf string
	parentInfo            os.FileInfo
	folder                *mutationFolder
	root                  *os.Root
	external, recursive   bool
	entries               []deleteEntry
}

type deleteEntry struct {
	name string
	info os.FileInfo
}

// Resolve ancestors but not the final entry: deleting a symlink unlinks it,
// and the approved path is the link itself, not the link's destination.
func planDelete(ctx context.Context, project, path string, recursive bool) (*deletePlan, error) {
	clean := filepath.Clean(path)
	if filepath.Dir(clean) == clean {
		return nil, newToolError(CodeDenied, "The filesystem root cannot be removed.", nil)
	}
	// At the Project tier the read boundary opens the folder and proves it is
	// in the project, and in Full it is the one the path rules decided about;
	// everything below goes through its handle.
	folder, leaf, err := openFolder(ctx, "delete", clean)
	if err != nil {
		folder.close()
		return nil, err
	}
	var parent string
	var root *os.Root
	if folder.held() {
		parent, root = folder.dir.Verdict().Path, folder.dir.Root()
	} else if parent, err = filepath.EvalSymlinks(filepath.Dir(clean)); err != nil {
		return nil, err
	} else if root, err = os.OpenRoot(parent); err != nil {
		return nil, err
	} else {
		folder.path = parent
	}
	mutationStep("checked")
	p := &deletePlan{rawPath: path, parent: parent, leaf: leaf, folder: folder, root: root, recursive: recursive}
	p.parentInfo, err = root.Lstat(".")
	if err != nil {
		p.close()
		return nil, err
	}

	if boundary := tools.ReadBoundaryFrom(ctx); project != "" && boundary != nil {
		project = boundary.Check(project).Path // named as the open folder is
	} else if project != "" {
		real, lookErr := "", errors.ErrUnsupported
		if folder.held() { // named as the open folder is
			real, _, lookErr = pathid.Look(project)
		}
		if lookErr != nil {
			real, err = filepath.EvalSymlinks(project)
		}
		project = real
	}
	rel, relErr := filepath.Rel(project, filepath.Join(parent, p.leaf))
	p.external = project == "" || err != nil || relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))

	p.entries, err = p.scan(ctx)
	if err != nil {
		p.close()
		return nil, err
	}
	if folder.held() && !folder.dir.HoldsDecided(p.leaf, p.entries[0].info) {
		p.close()
		return nil, folder.refuse(folder.dir.Verdict().Replaced(clean))
	}
	return p, nil
}

func (p *deletePlan) close() { _ = p.root.Close() }

func (p *deletePlan) scan(ctx context.Context) ([]deleteEntry, error) {
	info, err := p.root.Lstat(p.leaf)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []deleteEntry{{p.leaf, info}}, ctx.Err()
	}
	if !p.recursive {
		return nil, newToolError(CodePath, "A directory needs recursive:true before it can be deleted.", nil)
	}
	if !p.external {
		return []deleteEntry{{p.leaf, info}}, ctx.Err()
	}
	var entries []deleteEntry
	var bytes int
	var walk func(string, os.FileInfo) error
	walk = func(name string, info os.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		bytes += len(fmt.Sprintf("Path to delete: %q\n", filepath.Join(p.parent, name)))
		if bytes > askuser.MaxExactEffectBytes {
			return newToolError(CodeDenied, "The complete list of paths is too long to show for approval. No files were deleted.", nil)
		}
		entries = append(entries, deleteEntry{name, info})
		if !info.IsDir() {
			return nil
		}
		dir, err := p.root.Open(name)
		if err != nil {
			return err
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil || !os.SameFile(info, opened) {
			return errDeleteTargetChanged
		}
		for {
			chunk, err := dir.ReadDir(128)
			for _, child := range chunk {
				childName := filepath.Join(name, child.Name())
				childInfo, statErr := p.root.Lstat(childName)
				if statErr != nil {
					return statErr
				}
				if visitErr := walk(childName, childInfo); visitErr != nil {
					return visitErr
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	if err := walk(p.leaf, info); err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	return entries, nil
}

func (p *deletePlan) effect() toolperm.ExactEffect {
	paths := make([]string, len(p.entries))
	for i, entry := range p.entries {
		paths[i] = filepath.Join(p.parent, entry.name)
	}
	return toolperm.ExactEffect{Kind: toolperm.ExactDelete, Paths: paths}
}

var errDeleteTargetChanged = errors.New("The files selected for deletion changed. Review the current paths and request a new deletion.")

func (p *deletePlan) check(ctx context.Context) error {
	if !p.stillThere() {
		return p.changed()
	}
	entries, err := p.scan(ctx)
	if err != nil || len(entries) != len(p.entries) {
		return p.changed()
	}
	for i, entry := range entries {
		if p.entries[i].name != entry.name || !sameDeleteEntry(p.entries[i].info, entry.info) {
			return p.changed()
		}
	}
	return nil
}

// stillThere reports whether the path given leads to the open folder now. It
// only refuses: the deletion goes through the folder's handle.
func (p *deletePlan) stillThere() bool {
	if p.folder.held() {
		return p.folder.dir.IsStillAt(filepath.Dir(filepath.Clean(p.rawPath)))
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(p.rawPath))
	if err != nil || parent != p.parent {
		return false
	}
	info, err := os.Stat(parent)
	return err == nil && os.SameFile(info, p.parentInfo)
}

func sameDeleteEntry(before, now os.FileInfo) bool {
	return os.SameFile(before, now) && before.Mode() == now.Mode() &&
		(before.IsDir() || before.Size() == now.Size() && before.ModTime() == now.ModTime())
}

// checkInside refuses the delete of a folder when the operator's rules do not
// allow this agent to delete something in it.
func (p *deletePlan) checkInside(ctx context.Context) error {
	if !p.entries[0].info.IsDir() {
		return nil // decided when the call was
	}
	err := tools.CheckInside(ctx, p.folder.dir, p.leaf, filepath.Join(p.parent, p.leaf), p.entries[0].info, "")
	if errors.Is(err, tools.ErrInsideReplaced) {
		return p.folder.refuse(p.folder.dir.Replaced(p.rawPath))
	}
	return err
}

func (p *deletePlan) execute(ctx context.Context, checked bool) (int, error) {
	if !checked {
		if err := p.check(ctx); err != nil {
			return 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	mutationStep("rechecked")
	if err := p.checkInside(ctx); err != nil {
		return 0, err
	}
	mutationStep("judged")
	if !p.external && p.entries[0].info.IsDir() {
		if info, err := p.root.Lstat(p.leaf); err != nil || !sameDeleteEntry(p.entries[0].info, info) {
			return 0, p.changed()
		}
		if p.folder.rules {
			return p.removeChecked()
		}
		// RemoveAll can have removed some entries before an error.
		return -1, p.root.RemoveAll(p.leaf)
	}
	if p.folder.rules {
		return p.removeListed(ctx)
	}
	removed := 0
	// Remove only the entries shown in the approval, never recursively remove
	// whatever happens to be in a directory later. A newly added entry keeps
	// its parent nonempty and is not removed.
	for i := len(p.entries) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		entry := p.entries[i]
		info, err := p.root.Lstat(entry.name)
		if err != nil || !sameDeleteEntry(entry.info, info) {
			return removed, errDeleteTargetChanged
		}
		if err := p.root.Remove(entry.name); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
