package tools

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// The writes that touch an existing file go through the folder handles the
// boundary proved, as reads do: a folder or a file swapped after the check is
// neither written nor brought into the project.

// Move renames source to destination. What moves is the entry that was
// checked: on Windows through its own open handle, elsewhere by its folder's
// handle and undone when another file was in its place. A file that is also a
// credential file (a hard link) is refused, and so is a folder or link a is a verdict that is not
// Allowed and a nil error. An error that is EXDEV left both sides unchanged.
func (b *ReadBoundary) Move(source, destination string, overwrite bool) (ReadVerdict, error) {
	from, name, verdict, err := b.openWriteEntry(source)
	if from == nil {
		return verdict, err
	}
	defer from.Close()
	to, toName, verdict, err := b.openWriteEntry(destination)
	if to == nil {
		return verdict, err
	}
	defer to.Close()
	if info, err := to.root.Lstat(toName); overwrite && err == nil {
		if info.IsDir() {
			return verdict, &os.LinkError{Op: "rename", Old: source, New: destination, Err: fs.ErrExist}
		}
		if refused, carries := b.refuseCarrying(info, destination, filepath.Join(to.verdict.Path, toName), false); carries {
			return refused, nil // replacing a link takes it away too
		}
	}
	entry := from.verdict
	entry.Path = filepath.Join(entry.Path, name)
	return from.rename(name, source, entry, to, toName, overwrite)
}

// OpenAppend opens path to append to it, or creates it (created is then true),
// in the folder that was checked. An existing file that is a credential file
// by another name is refused before anything is written.
func (b *ReadBoundary) OpenAppend(path string) (file *os.File, created bool, verdict ReadVerdict, err error) {
	dir, name, verdict, err := b.openWriteEntry(path)
	if dir == nil {
		return nil, false, verdict, err
	}
	defer dir.Close()
	file, err = dir.root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		return file, true, verdict, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, false, verdict, err
	}
	if file, err = dir.root.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0); err != nil {
		return nil, false, verdict, err
	}
	verdict.Path = filepath.Join(verdict.Path, name)
	opened, ok := b.confirmOpen(file, path, verdict)
	if ok {
		entry, entryErr := dir.root.Lstat(name)
		info, infoErr := file.Stat()
		if entryErr != nil || infoErr != nil || !os.SameFile(entry, info) {
			opened, ok = changedVerdict(path, verdict.Path, "the file opened to append to is not the entry in the checked folder: it was replaced meanwhile"), false
		}
	}
	if !ok {
		_ = file.Close()
		return nil, false, opened, nil
	}
	return file, false, verdict, nil
}

// openWriteEntry opens the folder that holds path, proven to be in the project
// and outside Git metadata, and names path's entry in it. Reads are also
// allowed in added folders and in .git; writes are not.
func (b *ReadBoundary) openWriteEntry(path string) (*DirHandle, string, ReadVerdict, error) {
	path, err := filepath.Abs(path) // on Windows also drops what the system drops from a name's end
	if err != nil {
		return nil, "", ReadVerdict{}, err
	}
	folder, name := filepath.Dir(path), filepath.Base(path)
	if folder == path || !filepath.IsLocal(name) {
		return nil, "", ReadVerdict{}, &os.PathError{Op: "open", Path: path, Err: fs.ErrInvalid}
	}
	verdict := b.Check(folder)
	if !verdict.Allowed {
		return nil, "", verdict, nil
	}
	dir, verdict, err := b.OpenDir(verdict, folder)
	if dir == nil {
		return nil, "", verdict, err
	}
	self, err := dir.root.Open(".")
	if err != nil {
		_ = dir.Close()
		return nil, "", verdict, err
	}
	defer self.Close()
	final, err := finalPathOf(self)
	if err != nil {
		final = verdict.Path // OpenDir proved it the other way
	}
	if gitMetadataBySpelling(final) || !b.insideProject(final) {
		_ = dir.Close()
		return nil, "", changedVerdict(path, final, "the folder opened to write in is not in the project, or is Git metadata: the path changed after the write was allowed"), nil
	}
	return dir, name, verdict, nil
}

// insideProject reports a resolved path in a workspace root, by identity.
func (b *ReadBoundary) insideProject(path string) bool {
	for current := path; ; current = filepath.Dir(current) {
		if info := b.stat(current, false); info != nil {
			for _, folder := range b.folders {
				if folder.class == ReadPathProject && os.SameFile(info, folder.info) {
					return true
				}
			}
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
}

// privateMoveName is a name nothing else uses for an entry between two renames.
func privateMoveName() string { return ".gormlin-move-" + rand.Text() }
