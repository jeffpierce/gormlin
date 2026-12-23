package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// DirHandle is a folder a walk enumerates or a mutation works in, held open
// and proven inside the boundary by the operating system's own path for its
// handle. Everything below it (the folder's entries, their metadata, where its
// links lead, the files and folders opened) is reached through this handle,
// never by name again, so a folder swapped after the check is not followed.
type DirHandle struct {
	boundary *ReadBoundary
	root     *os.Root
	verdict  ReadVerdict
	decided  *decidedEntry // what a mutation in this folder was decided about
	// identified: the last ReadDir told which file each entry is (walk_dir.go).
	identified bool
}

// OpenDir opens an allowed verdict's folder and proves the handle.
func (b *ReadBoundary) OpenDir(verdict ReadVerdict, raw string) (*DirHandle, ReadVerdict, error) {
	root, err := (*os.Root)(nil), verdict.missing
	if err == nil {
		root, err = localFS.openRoot(verdict.Path)
	}
	if err != nil {
		refused, err := openFailed(raw, verdict, err)
		return nil, refused, err
	}
	return b.proveDir(root, verdict, raw)
}

func (b *ReadBoundary) proveDir(root *os.Root, verdict ReadVerdict, raw string) (*DirHandle, ReadVerdict, error) {
	self, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, verdict, err
	}
	opened, ok := b.confirmOpen(self, raw, verdict)
	_ = self.Close()
	if !ok {
		_ = root.Close()
		return nil, opened, nil
	}
	return &DirHandle{boundary: b, root: root, verdict: opened}, opened, nil
}

// Verdict is the decision the folder was opened on. Its path is the operating
// system's own for the handle.
func (d *DirHandle) Verdict() ReadVerdict { return d.verdict }

// ReadDir lists the folder through its handle.
func (d *DirHandle) ReadDir() (entries []fs.DirEntry, err error) {
	if d.boundary == nil {
		entries, d.identified, err = pathid.ListAt(d.root)
		return entries, err
	}
	self, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	return self.ReadDir(-1)
}

// Lstat reads an entry's own metadata through the folder's handle.
func (d *DirHandle) Lstat(name string) (fs.FileInfo, error) { return d.root.Lstat(name) }

// Stat is Lstat for what the entry leads to, a link followed from this folder.
// It decides nothing.
func (d *DirHandle) Stat(name string) (fs.FileInfo, error) {
	info, err := d.root.Lstat(name)
	if err != nil || !leadsElsewhere(info) {
		return info, err
	}
	if d.boundary == nil {
		verdict := d.judged(name, info, d.entryVerdict(name))
		return verdict.checked, verdict.missing
	}
	_, info, err = localFS.statAt(d.root, name)
	return info, err
}

// IsStillAt reports whether path leads to this folder now. It only ever
// refuses: nothing is reached through path.
func (d *DirHandle) IsStillAt(path string) bool {
	if d.boundary == nil {
		real, info := new(CallPlace).look(path)
		self, err := d.root.Lstat(".")
		return err == nil && info != nil && real == d.verdict.Path && os.SameFile(info, self)
	}
	verdict := d.boundary.Check(path)
	self, err := d.root.Lstat(".")
	return err == nil && verdict.Allowed && verdict.checked != nil && os.SameFile(verdict.checked, self)
}

// LeadsElsewhere is leadsElsewhere for the fs walk.
func LeadsElsewhere(info fs.FileInfo) bool { return leadsElsewhere(info) }

// leadsElsewhere is an entry that can lead out of its folder: a link, a
// junction or any other reparse point.
func leadsElsewhere(info fs.FileInfo) bool {
	return info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || pathid.IsReparsePoint(info)
}

// CheckChild decides the folder's entry name before it is shown, read or
// descended into; raw is its path as the caller names it. The metadata (not
// followed) is read through the folder's handle. A plain file or folder inside
// an allowed folder is inside it too, so only the credential list is checked;
// anything that can lead elsewhere is followed from this folder, and where it
// leads is checked in full. One that cannot be followed is refused. The fs
// list and search walk and the browser's folder page show an entry only when
// this allows it, and what is opened on the verdict must be what it was given
// for.
func (d *DirHandle) CheckChild(name, raw string) (fs.FileInfo, ReadVerdict, error) {
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, ReadVerdict{}, err
	}
	b, entry := d.boundary, d.entryVerdict(name)
	if b == nil {
		if !d.HoldsDecided(name, info) {
			return info, replacedVerdict(raw, entry.Path, notTheDecidedPlace), nil
		}
		if entry = d.judged(name, info, entry); entry.followed {
			entry = d.decidedLink(name, raw, entry)
		}
		return info, entry, nil
	}
	for _, spelling := range []string{entry.Path, raw} {
		if class, ok := b.credentialBySpelling(spelling); ok {
			return info, credentialVerdict(entry.Path, class), nil
		}
	}
	if leadsElsewhere(info) {
		if !d.HoldsDecided(name, info) {
			return info, replacedVerdict(raw, entry.Path, notTheDecidedPlace), nil
		}
		return info, d.decidedLink(name, raw, d.checkLink(name, raw)), nil
	}
	for _, root := range b.credentials {
		if root.info != nil && os.SameFile(info, root.info) {
			return info, credentialVerdict(entry.Path, root.class), nil
		}
	}
	if !d.HoldsDecided(name, info) {
		return info, replacedVerdict(raw, entry.Path, notTheDecidedPlace), nil
	}
	entry.checked = info
	return info, entry, nil
}

func (d *DirHandle) checkLink(name, raw string) ReadVerdict {
	link := filepath.Join(d.verdict.Path, name)
	path, target, err := localFS.statAt(d.root, name)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return networkLinkVerdict(raw, link, err)
	}
	if err != nil {
		return unfollowedVerdict(raw, err)
	}
	verdict := d.boundary.decide(raw, link, path, false)
	verdict.checked = target
	return verdict
}

// OpenSubdir opens the entry name, a plain folder, through this folder's
// handle and proves the new handle. A refusal is a nil handle and nil error.
func (d *DirHandle) OpenSubdir(name, raw string, verdict ReadVerdict) (*DirHandle, ReadVerdict, error) {
	if d.boundary == nil {
		return d.openJudgedDir(name, raw, verdict)
	}
	sub, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, verdict, err
	}
	return d.boundary.proveDir(sub, verdict, raw)
}

// OpenFile opens the entry name through this folder's handle, a link followed
// from here, and confirms the open file, as OpenVerdict does. A refusal is a
// nil file and nil error.
func (d *DirHandle) OpenFile(name, raw string, verdict ReadVerdict) (*os.File, ReadVerdict, error) {
	if d.boundary == nil {
		return d.openJudged(name, raw, verdict)
	}
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, verdict, err
	}
	var file *os.File
	if leadsElsewhere(info) {
		file, err = localFS.openAt(d.root, name)
	} else {
		file, err = d.root.Open(name)
	}
	if err != nil {
		refused, err := openFailed(raw, verdict, err)
		return nil, refused, err
	}
	opened, ok := d.boundary.confirmOpen(file, raw, verdict)
	if !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, opened, nil
}

// Close releases the folder's handle.
func (d *DirHandle) Close() error { return d.root.Close() }

// LeftOutNotice says how many entries a listing left out; empty for none.
func LeftOutNotice(count int) string {
	if count == 0 {
		return ""
	}
	subject := fmt.Sprintf("%d entries lead", count)
	if count == 1 {
		subject = "1 entry leads"
	}
	return subject + " outside the project folder and the folders the operator added, or into a credential location; project mode did not read them"
}
