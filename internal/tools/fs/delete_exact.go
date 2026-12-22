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
	"github.com/jeffpierce/gormlin/internal/toolperm"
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
	parent, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return nil, err
	}
	if filepath.Dir(clean) == clean {
		return nil, newToolError(CodeDenied, "The filesystem root cannot be removed.", nil)
	}
	mutationStep("checked")
	// At the Project tier the folder is opened by the read boundary, which
	// proves it is in the project; everything below goes through its handle.
	folder, leaf, err := openFolder(ctx, "delete", filepath.Join(parent, filepath.Base(clean)), false)
	if err != nil {
		return nil, err
	}
	var root *os.Root
	if folder.held() {
		root = folder.dir.Root()
	} else if root, err = os.OpenRoot(parent); err != nil {
		return nil, err
	}
	p := &deletePlan{rawPath: path, parent: parent, leaf: leaf, folder: folder, root: root, recursive: recursive}
	p.parentInfo, err = root.Lstat(".")
	if err != nil {
		p.close()
		return nil, err
	}

	if project != "" {
		project, err = filepath.EvalSymlinks(project)
	}
	rel, relErr := filepath.Rel(project, filepath.Join(parent, p.leaf))
	p.external = project == "" || err != nil || relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))

	p.entries, err = p.scan(ctx)
	if err != nil {
		p.close()
		return nil, err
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
	parent, err := filepath.EvalSymlinks(filepath.Dir(p.rawPath))
	if err != nil || parent != p.parent {
		return errDeleteTargetChanged
	}
	info, err := os.Stat(parent)
	if err != nil || !os.SameFile(info, p.parentInfo) {
		return errDeleteTargetChanged
	}
	entries, err := p.scan(ctx)
	if err != nil || len(entries) != len(p.entries) {
		return errDeleteTargetChanged
	}
	for i, entry := range entries {
		if p.entries[i].name != entry.name || !sameDeleteEntry(p.entries[i].info, entry.info) {
			return errDeleteTargetChanged
		}
	}
	return nil
}

func sameDeleteEntry(before, now os.FileInfo) bool {
	return os.SameFile(before, now) && before.Mode() == now.Mode() &&
		(before.IsDir() || before.Size() == now.Size() && before.ModTime() == now.ModTime())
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
	if !p.external && p.entries[0].info.IsDir() {
		// RemoveAll can have removed some entries before an error.
		return -1, p.root.RemoveAll(p.leaf)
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
