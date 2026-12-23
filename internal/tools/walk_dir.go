package tools

import (
	"io/fs"
	"os"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A list or search with no read boundary that path rules can decide goes
// through open folders as well, by the same walk. Such a DirHandle has a nil
// boundary: nothing is proven inside anything, but a verdict names the entry
// the rules decide about, and what is listed or read on it must be that entry.

// Judge is CheckChild for an entry as ReadDir gave it. The metadata is nil for
// a plain file the listing did not identify when identify is false: a rule can
// be about it only by its name then, and looking at each one takes time.
func (d *DirHandle) Judge(entry fs.DirEntry, raw string, identify bool) (fs.FileInfo, ReadVerdict, error) {
	name := entry.Name()
	if d.boundary != nil {
		return d.CheckChild(name, raw)
	}
	verdict := d.entryVerdict(name)
	var info fs.FileInfo
	var err error
	switch {
	case d.identified:
		info, err = entry.Info()
	case !identify && entry.Type()&(fs.ModeDir|fs.ModeSymlink|fs.ModeIrregular) == 0:
		return nil, verdict, nil
	default:
		info, err = d.root.Lstat(name)
	}
	if err != nil {
		return nil, verdict, err
	}
	if info.Mode().Type() != entry.Type() {
		return info, replacedVerdict(raw, verdict.Path, notTheCheckedEntry), nil
	}
	return info, d.judged(name, info, verdict), nil
}

// judged fills in what the entry leads to. A link that leads nowhere is judged
// at its own place, and cannot be opened.
func (d *DirHandle) judged(name string, info fs.FileInfo, verdict ReadVerdict) ReadVerdict {
	if verdict.checked = info; !leadsElsewhere(info) {
		return verdict
	}
	verdict.followed, verdict.checked = true, nil
	file, err := pathid.FollowAt(d.root, name, false)
	if err != nil {
		verdict.missing = err
		return verdict
	}
	defer file.Close()
	path, err := finalPathOf(file)
	if err == nil {
		info, err = file.Stat()
	}
	if err != nil {
		verdict.missing = err
		return verdict
	}
	verdict.Path, verdict.checked = path, info
	return verdict
}

// Look is the metadata of a judged entry, of what a link leads to. ok is false
// when another entry is in its place. info is what Judge returned.
func (d *DirHandle) Look(name string, info fs.FileInfo, verdict ReadVerdict) (now fs.FileInfo, ok bool, err error) {
	if verdict.followed || !d.identified {
		return verdict.checked, true, verdict.missing
	}
	// A listing can be behind on the size and time of a file in use.
	now, err = d.root.Lstat(name)
	switch {
	case os.IsNotExist(err):
		return nil, true, err
	case err != nil:
		return info, true, nil // another program holds it for itself
	}
	return now, os.SameFile(now, info), nil
}

// openJudged is OpenFile without a boundary.
func (d *DirHandle) openJudged(name, raw string, verdict ReadVerdict) (*os.File, ReadVerdict, error) {
	if verdict.missing != nil {
		return nil, verdict, verdict.missing
	}
	var file *os.File
	var err error
	if verdict.followed {
		file, err = pathid.FollowAt(d.root, name, true)
	} else {
		file, err = d.root.Open(name)
	}
	if err != nil {
		refused, err := d.replacedNow(name, raw, verdict, err)
		return nil, refused, err
	}
	if !verdict.isChecked(file) {
		_ = file.Close()
		return nil, replacedVerdict(raw, verdict.Path, notTheCheckedEntry), nil
	}
	return file, verdict, nil
}

// openJudgedDir is OpenSubdir without a boundary.
func (d *DirHandle) openJudgedDir(name, raw string, verdict ReadVerdict) (*DirHandle, ReadVerdict, error) {
	sub, err := d.root.OpenRoot(name)
	if err != nil && verdict.followed {
		sub, err = os.OpenRoot(raw) // a folder of a cloud drive; its identity is compared below
	}
	if err != nil {
		refused, err := d.replacedNow(name, raw, verdict, err)
		return nil, refused, err
	}
	return d.boundary.proveDir(sub, verdict, raw)
}

// replacedNow tells an entry that cannot be opened from one another took the
// place of: a link, say, which an os.Root does not follow out of its folder.
func (d *DirHandle) replacedNow(name, raw string, verdict ReadVerdict, err error) (ReadVerdict, error) {
	if now, statErr := d.root.Lstat(name); !verdict.followed && statErr == nil && !os.SameFile(now, verdict.checked) {
		return replacedVerdict(raw, verdict.Path, notTheCheckedEntry), nil
	}
	return verdict, err
}
