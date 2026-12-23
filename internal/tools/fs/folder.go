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
// folder swapped for a link after the check is not followed. In Full it is the
// same when the operator's path rules can decide the call: the folder is the one
// they decided about. Else dir is nil and the same steps take the entry's path.
type mutationFolder struct {
	dir    *tools.DirHandle
	path   string // as the caller names it: for messages, and where there is no dir
	rules  bool   // held to what the path rules decided about, by no boundary
	refuse func(tools.ReadVerdict) error
	// missing is set until make when folders on the way do not exist: it holds
	// the last one that does, which was checked, and the others are made there.
	missing *tools.WriteFolder
}

// openFolder opens the folder that holds path and names path's entry in it. A
// missing folder is an error that is fs.ErrNotExist at the Project tier, with a
// folder that make can make, and shows at the first step at the others. The
// folder is nil with every other error.
func openFolder(ctx context.Context, action, path string) (*mutationFolder, string, error) {
	f, name := &mutationFolder{path: filepath.Dir(path)}, filepath.Base(path)
	open := func(path string) (*tools.WriteFolder, tools.ReadVerdict, error) {
		return tools.OpenDecidedFolder(ctx, path)
	}
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		open = boundary.OpenWriteFolder
	} else if f.rules = tools.DecidedByRules(ctx, path); !f.rules {
		return f, name, nil
	}
	f.refuse = func(verdict tools.ReadVerdict) error {
		if f.rules {
			verdict = verdict.ByRules()
		}
		return readRefused(ctx, action, verdict)
	}
	folder, verdict, err := open(path)
	if err != nil {
		return nil, "", err
	}
	if folder == nil {
		return nil, "", f.refuse(verdict)
	}
	if len(folder.Missing) > 0 {
		f.missing = folder
		return f, folder.Name, &os.PathError{Op: "open", Path: f.path, Err: iofs.ErrNotExist}
	}
	f.dir = folder.Dir
	return f, folder.Name, nil
}

// make makes the folders that are missing, in the folder openFolder checked if
// it did.
func (f *mutationFolder) make() error {
	if f.refuse == nil {
		return os.MkdirAll(f.path, 0o755)
	}
	if f.missing == nil {
		return nil
	}
	folder, verdict, err := f.missing.Make()
	f.missing = nil
	if err == nil && folder == nil {
		err = f.refuse(verdict)
	}
	if err == nil {
		f.dir = folder.Dir
	}
	return err
}

// held reports a folder that is open: it exists and is not opened again.
func (f *mutationFolder) held() bool { return f != nil && f.dir != nil }

func (f *mutationFolder) close() {
	if f.held() {
		_ = f.dir.Close()
	}
	if f != nil && f.missing != nil {
		_ = f.missing.Dir.Close()
	}
}

func (f *mutationFolder) entry(name string) string { return filepath.Join(f.path, name) }

// real is entry by the real path of the open folder.
func (f *mutationFolder) real(name string) string {
	switch {
	case f.missing != nil:
		return f.missing.Path()
	case f.dir != nil:
		return filepath.Join(f.dir.Verdict().Path, name)
	}
	return f.entry(name)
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
	return f.dir.Stat(name)
}

func (f *mutationFolder) open(name string) (*os.File, error) {
	if f.dir == nil {
		return os.Open(f.entry(name))
	}
	file, verdict, err := f.dir.OpenEntry(name, f.entry(name))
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

// takeAside renames the entry to a private name and returns that name. only is
// the entry it must still be, known at the Project tier.
func (f *mutationFolder) takeAside(name string, only os.FileInfo) (string, error) {
	if f.dir != nil {
		private := ".gormlin-move-" + rand.Text()
		return private, f.rename(name, f, private, false, only)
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
