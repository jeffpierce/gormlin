package fs

import (
	"context"
	"crypto/rand"
	"errors"
	iofs "io/fs"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// mutationFolder is the folder a mutation works in, and what it does there. At
// the Project tier the read boundary opened the folder and proved it is in the
// project, and every step names an entry relative to that one handle, so a
// folder swapped for a link after the check is not followed. At the other
// tiers dir is nil and the same steps take the entry's path.
type mutationFolder struct {
	dir      *tools.DirHandle
	boundary *tools.ReadBoundary
	path     string
	refuse   func(tools.ReadVerdict) error
}

// openFolder opens the folder that holds path and names path's entry in it.
// create makes the missing folders. Without it, a missing folder is an error
// that is fs.ErrNotExist at the Project tier, and shows at the first step at
// the others. The folder is nil with every error.
func openFolder(ctx context.Context, action, path string, create bool) (*mutationFolder, string, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		if create {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return nil, "", err
			}
		}
		return &mutationFolder{path: filepath.Dir(path)}, filepath.Base(path), nil
	}
	refuse := func(verdict tools.ReadVerdict) error { return readRefused(ctx, action, verdict) }
	dir, name, verdict, err := boundary.OpenWriteFolder(path, create)
	if err != nil {
		return nil, "", err
	}
	if dir == nil {
		return nil, "", refuse(verdict)
	}
	return &mutationFolder{dir: dir, boundary: boundary, path: filepath.Dir(path), refuse: refuse}, name, nil
}

// held reports a folder that is open: it exists and is not opened again.
func (f *mutationFolder) held() bool { return f != nil && f.dir != nil }

func (f *mutationFolder) close() {
	if f.held() {
		_ = f.dir.Close()
	}
}

func (f *mutationFolder) entry(name string) string { return filepath.Join(f.path, name) }

func isLink(info os.FileInfo) bool {
	return info.Mode()&(iofs.ModeSymlink|iofs.ModeIrregular) != 0
}

func (f *mutationFolder) lstat(name string) (os.FileInfo, error) {
	if f.dir == nil {
		return os.Lstat(f.entry(name))
	}
	return f.dir.Lstat(name)
}

// stat follows a link; its result is compared, and never leaves the tool
// before the file is known to be the one that was published.
func (f *mutationFolder) stat(name string) (os.FileInfo, error) {
	if f.dir == nil {
		return os.Stat(f.entry(name))
	}
	info, err := f.dir.Lstat(name)
	if err == nil && isLink(info) {
		return f.boundary.Stat(f.entry(name))
	}
	return info, err
}

func (f *mutationFolder) open(name string) (*os.File, error) {
	if f.dir == nil {
		return os.Open(f.entry(name))
	}
	info, err := f.dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	var file *os.File
	var verdict tools.ReadVerdict
	if isLink(info) {
		file, verdict, err = f.boundary.Open(f.entry(name))
	} else {
		file, verdict, err = f.dir.OpenEntry(name, f.entry(name))
	}
	if err == nil && file == nil {
		err = f.refuse(verdict)
	}
	return file, err
}

// createStage makes an empty private file to write in.
func (f *mutationFolder) createStage(mode os.FileMode) (*os.File, string, error) {
	if f.dir != nil {
		stage := ".gormlin-fs-" + rand.Text()
		file, err := f.dir.Root().OpenFile(stage, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		return file, stage, err
	}
	file, err := os.CreateTemp(f.path, ".gormlin-fs-*")
	if err != nil {
		return nil, "", err
	}
	stage := filepath.Base(file.Name())
	if err = file.Close(); err == nil {
		file, err = os.OpenFile(f.entry(stage), os.O_WRONLY|os.O_TRUNC, mode)
	}
	if err != nil {
		f.removeStage(stage)
		return nil, "", err
	}
	return file, stage, nil
}

func (f *mutationFolder) remove(name string) error {
	if f.dir == nil {
		return os.Remove(f.entry(name))
	}
	return f.dir.Root().Remove(name)
}

// preserveMetadata gives the open stage the metadata of the file it replaces.
func (f *mutationFolder) preserveMetadata(name, stage string, file *os.File, before os.FileInfo) error {
	if f.dir == nil {
		return preserveMetadata(f.entry(name), f.entry(stage), before)
	}
	source, err := f.dir.Root().OpenFile(name, os.O_RDONLY|metadataSourceFlags, 0)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, info) {
		return errors.New("the file to replace was itself replaced while its metadata was copied")
	}
	return copyMetadata(source, file)
}

// rename moves the entry name to the folder to. only, when given, is the file
// that name must still be.
func (f *mutationFolder) rename(name string, to *mutationFolder, toName string, overwrite bool, only os.FileInfo) error {
	if f.dir == nil {
		return publishFile(f.entry(name), to.entry(toName), overwrite)
	}
	verdict, err := f.dir.Rename(name, f.entry(name), to.dir, toName, overwrite, only)
	if err == nil && !verdict.Allowed {
		return f.refuse(verdict)
	}
	return err
}

// publish puts the written stage in place under name and flushes the folder.
func (f *mutationFolder) publish(stage, name string, existing bool, written os.FileInfo) error {
	if f.dir == nil {
		return publishReplacement(f.entry(stage), f.entry(name), existing)
	}
	if err := f.rename(stage, f, name, existing, written); err != nil {
		return err
	}
	return f.sync(name)
}

// takeAside renames the entry to a private name and returns that name.
func (f *mutationFolder) takeAside(name string) (string, error) {
	if f.dir != nil {
		private := ".gormlin-move-" + rand.Text()
		return private, f.rename(name, f, private, false, nil)
	}
	file, err := os.CreateTemp(f.path, ".gormlin-move-*")
	if err != nil {
		return "", err
	}
	private := filepath.Base(file.Name())
	if err = file.Close(); err == nil {
		err = os.Rename(f.entry(name), f.entry(private))
	}
	if err != nil {
		f.removeStage(private)
	}
	return private, err
}

// sync flushes the folder after the entry name changed.
func (f *mutationFolder) sync(name string) error {
	if f.dir == nil {
		return flushParent(f.entry(name))
	}
	self, err := f.dir.Root().Open(".")
	return syncFolder(self, err, f.entry(name))
}

var errPublishedReplaced = errors.New("the published file was replaced meanwhile")

// published is the metadata of the entry name, which at the Project tier must
// still be the file this mutation wrote.
func (f *mutationFolder) published(name string, written os.FileInfo) (os.FileInfo, error) {
	info, err := f.stat(name)
	if err == nil && f.dir != nil && !os.SameFile(info, written) {
		return nil, errPublishedReplaced
	}
	return info, err
}
