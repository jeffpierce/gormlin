package tools

import (
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"io/fs"
	"os"
	"path/filepath"
)

// CheckEntry decides one entry a list or search walk meets, before the walk
// descends into it or reads it. parent is the verdict of the folder holding
// it, and info is the entry's own metadata (not followed), read through that
// folder's verified handle. A plain file or folder inside an allowed folder is
// inside it too, so only the credential list is checked; a link, a junction,
// any other reparse point or an entry with no metadata is resolved and
// checked in full.
func (b *ReadBoundary) CheckEntry(parent ReadVerdict, path string, info fs.FileInfo) ReadVerdict {
	if !parent.Allowed || info == nil || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || pathid.IsReparsePoint(info) {
		return b.Check(path)
	}
	resolved := filepath.Join(parent.Path, info.Name())
	for _, spelling := range []string{resolved, path} {
		if class, ok := b.credentialBySpelling(spelling); ok {
			return credentialVerdict(resolved, class)
		}
	}
	for _, root := range b.credentials {
		if root.info != nil && os.SameFile(info, root.info) {
			return credentialVerdict(resolved, root.class)
		}
	}
	return ReadVerdict{Allowed: true, Path: resolved, PathClass: parent.PathClass, Rule: parent.Rule, Cause: parent.Cause}
}

// DirHandle is a folder a walk enumerates, held open and proven inside the
// boundary by the operating system's own path for its handle. Everything the
// walk reads below it (the folder's entries, their metadata, the files and
// folders it opens) is reached through this handle, never by name again, so a
// folder swapped for a link after the check is not followed.
type DirHandle struct {
	boundary *ReadBoundary
	root     *os.Root
	verdict  ReadVerdict
}

// OpenDir opens an allowed verdict's folder and proves the handle.
func (b *ReadBoundary) OpenDir(verdict ReadVerdict, raw string) (*DirHandle, ReadVerdict, error) {
	root, err := localFS.openRoot(verdict.Path)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return nil, networkAtOpenVerdict(raw, verdict.Path, err), nil
	}
	if errors.Is(err, pathid.ErrPathChanged) {
		return nil, changedVerdict(raw, verdict.Path, err.Error()), nil
	}
	if err != nil {
		return nil, verdict, err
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
	return &DirHandle{boundary: b, root: root, verdict: verdict}, verdict, nil
}

// Verdict is the decision the folder was opened on.
func (d *DirHandle) Verdict() ReadVerdict { return d.verdict }

// ReadDir lists the folder through its handle.
func (d *DirHandle) ReadDir() ([]fs.DirEntry, error) {
	self, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	return self.ReadDir(-1)
}

// Lstat reads an entry's own metadata through the folder's handle.
func (d *DirHandle) Lstat(name string) (fs.FileInfo, error) { return d.root.Lstat(name) }

// CheckChild decides the folder's entry name, whose path is raw: on its own
// metadata, read through the folder's handle. The fs list and search walk and
// the browser's folder page show an entry only when this allows it.
func (d *DirHandle) CheckChild(name, raw string) (fs.FileInfo, ReadVerdict, error) {
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, ReadVerdict{}, err
	}
	return info, d.boundary.CheckEntry(d.verdict, raw, info), nil
}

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

// OpenSubdir opens the entry name, a plain folder, through this folder's
// handle and proves the new handle. A refusal is a nil handle and nil error.
func (d *DirHandle) OpenSubdir(name, raw string, verdict ReadVerdict) (*DirHandle, ReadVerdict, error) {
	sub, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, verdict, err
	}
	return d.boundary.proveDir(sub, verdict, raw)
}

// OpenFile opens the entry name through this folder's handle and confirms the
// open file, as OpenVerdict does. A refusal is a nil file and nil error.
func (d *DirHandle) OpenFile(name, raw string, verdict ReadVerdict) (*os.File, ReadVerdict, error) {
	file, err := d.root.Open(name)
	if err != nil {
		return nil, verdict, err
	}
	if opened, ok := d.boundary.confirmOpen(file, raw, verdict); !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, verdict, nil
}

// Close releases the folder's handle.
func (d *DirHandle) Close() error { return d.root.Close() }

// Open checks raw and opens what the verdict allowed, then confirms the open
// handle is where the check looked: the operating system's own path for the
// handle must be allowed too. A refusal comes back as a verdict with a nil
// file and nil error; err is an open failure on an allowed path.
func (b *ReadBoundary) Open(raw string) (*os.File, ReadVerdict, error) {
	verdict := b.Check(raw)
	if !verdict.Allowed {
		return nil, verdict, nil
	}
	return b.OpenVerdict(verdict, raw)
}

// OpenVerdict opens an allowed verdict's path and confirms the handle, as Open.
func (b *ReadBoundary) OpenVerdict(verdict ReadVerdict, raw string) (*os.File, ReadVerdict, error) {
	file, err := localFS.open(verdict.Path)
	if errors.Is(err, pathid.ErrNetworkPath) {
		return nil, networkAtOpenVerdict(raw, verdict.Path, err), nil
	}
	if errors.Is(err, pathid.ErrPathChanged) {
		return nil, changedVerdict(raw, verdict.Path, err.Error()), nil
	}
	if err != nil {
		return nil, verdict, err
	}
	if opened, ok := b.confirmOpen(file, raw, verdict); !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, verdict, nil
}

func (b *ReadBoundary) confirmOpen(file *os.File, raw string, verdict ReadVerdict) (ReadVerdict, bool) {
	final, err := finalPathOf(file)
	if err != nil && !errors.Is(err, pathid.ErrUnsupported) {
		// The platform can name an open file and failed to: the open is not
		// proven, so it is refused, never decided by the weaker check below.
		return changedVerdict(raw, verdict.Path, "the operating system could not name the opened file, so it was not proven inside the boundary: "+err.Error()), false
	}
	if err == nil {
		opened := b.decide(raw, final, final, false)
		if opened.Allowed {
			return b.confirmNotCredentialLink(file, raw, verdict)
		}
		if opened.Rule == ReadRuleCredential {
			opened.Cause = "the file opened is inside a credential location (" + opened.PathClass + "): the path changed between the check and the open"
			return opened, false
		}
		return changedVerdict(raw, final, "the file opened is outside every allowed folder: the path changed between the check and the open"), false
	}
	// No handle path on this platform: the handle must be the file now at the
	// checked path, and that path must still resolve to itself.
	handleInfo, handleErr := file.Stat()
	pathInfo, pathErr := os.Stat(verdict.Path)
	again, againErr := pathid.Resolve(verdict.Path)
	if handleErr == nil && pathErr == nil && againErr == nil && again == verdict.Path && os.SameFile(handleInfo, pathInfo) {
		return b.confirmNotCredentialLink(file, raw, verdict)
	}
	return changedVerdict(raw, verdict.Path, "the file opened is not the file checked: the path changed between the check and the open"), false
}

// networkAtOpenVerdict is a path that passed the check and, by the time it was
// opened, led through a link to a network location: the walk refused the hop
// before anything there was opened.
func networkAtOpenVerdict(raw, path string, err error) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
		Cause: "the path changed between the check and the open: " + err.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) +
			" changed while it was being opened and now leads to a network location, which is not opened"}
}

func changedVerdict(raw, path, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: cause,
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " changed while it was being opened and now leads outside them"}
}
