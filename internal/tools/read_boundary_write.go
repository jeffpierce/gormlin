package tools

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A mutation works in the folder the boundary proved: the folder is opened
// once, and every later step names an entry of it relative to that handle. A
// folder or a file swapped after the check is neither written nor read back.

// WriteFolder is the folder a mutation of one entry works in. Missing names
// the folders on the way that do not exist: Dir is then the last one that
// does, and Make makes the others from there, so they are made in the folder
// that was checked and not where its name leads to later.
type WriteFolder struct {
	Dir     *DirHandle
	Name    string // the entry
	Missing []string
	path    string
	decided *decidedEntry
}

// OpenWriteFolder opens the folder that holds path, proven to be in the
// project and outside Git metadata. Reads are also allowed in added folders
// and in .git; writes are not. A refusal is a nil folder, its verdict and a
// nil error.
func (b *ReadBoundary) OpenWriteFolder(path string) (*WriteFolder, ReadVerdict, error) {
	path, err := filepath.Abs(path) // on Windows also drops what the system drops from a name's end
	if err != nil {
		return nil, ReadVerdict{}, err
	}
	out := &WriteFolder{Name: filepath.Base(path), path: path}
	var ok bool
	if out.decided, ok = b.decidedWrite(path); !ok {
		return nil, replacedVerdict(path, path, "the permission decision was not made about this path"), nil
	}
	folder := filepath.Dir(path)
	if folder == path || !filepath.IsLocal(out.Name) {
		return nil, ReadVerdict{}, &os.PathError{Op: "open", Path: path, Err: fs.ErrInvalid}
	}
	for ; ; folder = filepath.Dir(folder) {
		verdict := b.Check(folder)
		if !verdict.Allowed {
			return nil, verdict, nil
		}
		verdict.decided = out.decided != nil
		at := verdict.Path
		dir, verdict, err := b.OpenDir(verdict, folder)
		if errors.Is(err, fs.ErrNotExist) && filepath.Dir(folder) != folder {
			out.Missing = append([]string{filepath.Base(folder)}, out.Missing...)
			continue
		}
		if dir != nil {
			dir, verdict, err = dir.proveWritable(folder)
		}
		if dir == nil {
			return nil, verdict, err
		}
		out.Dir = dir
		if out.decided != nil && !b.inDecidedFolder(out, at) {
			_ = dir.Close()
			return nil, replacedVerdict(path, at, notTheDecidedPlace), nil
		}
		break
	}
	if len(out.Missing) == 0 {
		return out.checkEntry()
	}
	return out, out.Dir.verdict, nil
}

// Make makes the missing folders, each in the one before it. The folder is
// closed on a refusal or an error, which it returns as OpenWriteFolder does.
func (w *WriteFolder) Make() (*WriteFolder, ReadVerdict, error) {
	for len(w.Missing) > 0 {
		sub, verdict, err := w.Dir.makeSubdir(w.Missing[0], w.path)
		_ = w.Dir.Close()
		if sub == nil {
			return nil, verdict, err
		}
		w.Dir, w.Missing = sub, w.Missing[1:]
	}
	return w.checkEntry()
}

func (w *WriteFolder) checkEntry() (*WriteFolder, ReadVerdict, error) {
	if refused, ok := w.Dir.writableEntry(w.Name, w.path); !ok {
		_ = w.Dir.Close()
		return nil, refused, nil
	}
	if w.decided != nil {
		if refused, ok := w.Dir.takeDecided(w.decided, w.path); !ok {
			_ = w.Dir.Close()
			return nil, refused, nil
		}
	}
	return w, w.Dir.verdict, nil
}

// makeSubdir makes the folder name, or takes one made meanwhile, and opens it.
func (d *DirHandle) makeSubdir(name, raw string) (*DirHandle, ReadVerdict, error) {
	if refused, ok := d.writableEntry(name, raw); !ok {
		return nil, refused, nil
	}
	if err := d.root.Mkdir(name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, d.verdict, err
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, d.verdict, err
	}
	return d.enter(name, raw, info)
}

// enter opens the folder name, seen as info, to write in.
func (d *DirHandle) enter(name, raw string, info fs.FileInfo) (*DirHandle, ReadVerdict, error) {
	verdict := d.entryVerdict(name)
	if !info.IsDir() || pathid.IsReparsePoint(info) {
		return nil, d.changed(raw, verdict.Path, "the folder to make is now a link or a file"), nil
	}
	verdict.checked = info
	sub, opened, err := d.OpenSubdir(name, raw, verdict)
	if sub == nil {
		return nil, opened, err
	}
	return sub.proveWritable(raw)
}

// proveWritable keeps the folder open if it is in the project and outside Git
// metadata by the operating system's own path for its handle.
func (d *DirHandle) proveWritable(raw string) (*DirHandle, ReadVerdict, error) {
	if d.boundary == nil {
		return d, d.verdict, nil
	}
	self, err := d.root.Open(".")
	if err != nil {
		_ = d.Close()
		return nil, d.verdict, err
	}
	defer self.Close()
	final, err := finalPathOf(self)
	if err != nil {
		final = d.verdict.Path // OpenDir proved it the other way
	}
	if gitMetadataBySpelling(final) || !d.boundary.insideProject(final) {
		_ = d.Close()
		return nil, changedVerdict(raw, final, "the folder opened to write in is not in the project, or is Git metadata: the path changed after the write was allowed"), nil
	}
	return d, d.verdict, nil
}

// writableEntry refuses an entry that is a credential location or .git in the
// folder that was opened. The write was allowed on the path; the folder can be
// another one of the project by now.
func (d *DirHandle) writableEntry(name, raw string) (ReadVerdict, bool) {
	entry := d.entryVerdict(name)
	if d.boundary == nil {
		return entry, true
	}
	if class, ok := d.boundary.credentialBySpelling(entry.Path); ok {
		return credentialVerdict(entry.Path, class), false
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return entry, true // a new name; an entry that cannot be read cannot be opened either
	}
	for _, root := range d.boundary.credentials {
		if root.info != nil && os.SameFile(info, root.info) {
			return credentialVerdict(entry.Path, root.class), false
		}
	}
	if git, err := d.root.Lstat(".git"); err == nil && os.SameFile(info, git) {
		return changedVerdict(raw, entry.Path, "the entry to write is Git metadata"), false
	}
	return entry, true
}

func (d *DirHandle) entryVerdict(name string) ReadVerdict {
	verdict := d.verdict
	verdict.Path, verdict.checked, verdict.missing = filepath.Join(verdict.Path, name), nil, nil // not yet known for the entry
	verdict.decided, verdict.followed = false, false
	return verdict
}

// Root is the open folder, for the steps of a mutation that need no check of
// their own: whatever its entries are swapped for, it does not lead out.
func (d *DirHandle) Root() *os.Root { return d.root }

// OpenEntry checks the entry name as CheckChild does and opens it to read it.
func (d *DirHandle) OpenEntry(name, raw string) (*os.File, ReadVerdict, error) {
	_, verdict, err := d.CheckChild(name, raw)
	if err != nil || !verdict.Allowed {
		return nil, verdict, err
	}
	return d.OpenFile(name, raw, verdict)
}

// Rename moves the entry name to the folder to. What moves is the entry that
// was checked: on Windows through its own open handle, elsewhere by its
// folder's handle and undone when another file was in its place. A file that
// is also a credential file (a hard link) is refused, and so is a folder or
// link that a credential location is known through, and an entry that is not
// only, when only is given. A refusal is a verdict that is not Allowed and
// a nil error. An error that is EXDEV left both sides unchanged.
func (d *DirHandle) Rename(name, raw string, to *DirHandle, toName string, overwrite bool, only fs.FileInfo) (ReadVerdict, error) {
	verdict := d.entryVerdict(name)
	if info, err := to.root.Lstat(toName); overwrite && err == nil && info.IsDir() {
		return verdict, &os.LinkError{Op: "rename", Old: raw, New: to.entryVerdict(toName).Path, Err: fs.ErrExist}
	}
	if only == nil && d.decided != nil && name == d.decided.name {
		only = d.decided.spot.info
	}
	if only != nil && !d.HoldsDecided(name, only) {
		return replacedVerdict(raw, verdict.Path, notTheDecidedPlace), nil
	}
	if info, err := to.root.Lstat(toName); overwrite && err == nil {
		target := to.entryVerdict(toName).Path
		if !to.HoldsDecided(toName, info) {
			return replacedVerdict(target, to.verdict.Path, notTheDecidedPlace), nil
		}
		if refused, carries := d.boundary.refuseCarrying(info, target, target, false); carries {
			return refused, nil // replacing a link takes it away too
		}
	}
	verdict, err := d.rename(name, raw, verdict, to, toName, overwrite, only)
	if err == nil && verdict.Allowed {
		to.nowHolds(toName, only)
	}
	return verdict, err
}

// OpenAppend opens the entry name to append to it, or creates it (created is
// then true). An existing file that is a credential file by another name is
// refused before anything is written.
func (d *DirHandle) OpenAppend(name, raw string) (file *os.File, created bool, verdict ReadVerdict, err error) {
	verdict = d.entryVerdict(name)
	file, err = d.root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		if info, err := file.Stat(); err == nil {
			d.nowHolds(name, info)
		}
		return file, true, verdict, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, false, verdict, err
	}
	if file, err = d.root.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0); err != nil {
		return nil, false, verdict, err
	}
	opened, ok := d.boundary.confirmOpen(file, raw, verdict)
	if ok {
		entry, entryErr := d.root.Lstat(name)
		info, infoErr := file.Stat()
		if entryErr != nil || infoErr != nil || !os.SameFile(entry, info) {
			opened, ok = d.changed(raw, verdict.Path, "the file opened to append to is not the entry in the checked folder: it was replaced meanwhile"), false
		} else if !d.HoldsDecided(name, info) {
			opened, ok = replacedVerdict(raw, verdict.Path, notTheDecidedPlace), false
		}
	}
	if !ok {
		_ = file.Close()
		return nil, false, opened, nil
	}
	return file, false, verdict, nil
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

const notTheGivenFile = "the entry to move or publish is not the file that was checked or written: it was replaced meanwhile"

// privateMoveName is a name nothing else uses for an entry between two renames.
func privateMoveName() string { return ".gormlin-move-" + rand.Text() }
