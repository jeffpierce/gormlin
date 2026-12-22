package tools

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// HoldsDecided reports whether info, of the entry name, is what a mutation in
// this folder was decided about; true for every entry no decision names.
func (d *DirHandle) HoldsDecided(name string, info fs.FileInfo) bool {
	return d.decided == nil || name != d.decided.name || d.decided.spot.is(info)
}

// nowHolds records what the call itself put under the decided name.
func (d *DirHandle) nowHolds(name string, info fs.FileInfo) {
	if d.decided == nil || name != d.decided.name {
		return
	}
	if info == nil {
		info, _ = d.root.Lstat(name)
	}
	d.decided.spot.info = info
}

// takeDecided binds the open folder to the entry the decision named: what is
// there now must be it, and must stay it.
func (d *DirHandle) takeDecided(entry *decidedEntry, raw string) (ReadVerdict, bool) {
	info, err := d.root.Lstat(entry.name)
	if err != nil {
		info = nil
	}
	if !entry.spot.is(info) && !d.boundary.decideAgain(entry.spot, info) {
		return replacedVerdict(raw, entry.spot.path, notTheDecidedPlace), false
	}
	d.decided = entry
	return d.verdict, true
}

// decidedLink holds the verdict on a link to where the decision saw it lead.
func (d *DirHandle) decidedLink(name, raw string, verdict ReadVerdict) ReadVerdict {
	if d.decided == nil || name != d.decided.name || !verdict.Allowed {
		return verdict
	}
	if real := d.decided.place.real; real == nil || real.path != verdict.Path || !real.is(verdict.checked) {
		return replacedVerdict(raw, verdict.Path, notTheDecidedPlace)
	}
	return verdict
}

// leadsTo is what the names of below lead to from this folder, nil for
// nothing. The first link on the way is followed from the folder that holds it.
func (d *DirHandle) leadsTo(below string) (fs.FileInfo, error) {
	names := strings.Split(below, string(filepath.Separator))
	root := d.root
	defer func() {
		if root != d.root {
			_ = root.Close()
		}
	}()
	for i, name := range names {
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if leadsElsewhere(info) {
			path, target, err := localFS.statAt(root, name)
			if err != nil || i == len(names)-1 {
				return target, err
			}
			target, err = localFS.stat(filepath.Join(append([]string{path}, names[i+1:]...)...))
			if os.IsNotExist(err) {
				return nil, nil
			}
			return target, err
		}
		if i == len(names)-1 {
			return info, nil
		}
		next, err := root.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		if root != d.root {
			_ = root.Close()
		}
		root = next
		if self, err := root.Lstat("."); err != nil || !os.SameFile(self, info) {
			return nil, os.ErrInvalid
		}
	}
	return nil, os.ErrInvalid
}

// Keep is the verdict a file is opened on when it was checked twice, by its
// path and then in its open folder: the first one, if a decision holds it.
func (v ReadVerdict) Keep(raw string, again ReadVerdict) ReadVerdict {
	switch {
	case !v.decided || !again.Allowed:
		return again
	case !sameEntry(v.checked, again.checked):
		return replacedVerdict(raw, again.Path, notTheDecidedPlace)
	}
	return v
}

// stillLeads reports whether a verdict's path leads to itself and to the open
// file: the system can spell the path of an open file in another way.
func (v ReadVerdict) stillLeads(file *os.File) bool {
	again, err := localFS.resolve(v.Path)
	if err != nil || again != v.Path {
		return false
	}
	info, err := localFS.stat(again)
	self, selfErr := file.Stat()
	return err == nil && selfErr == nil && os.SameFile(info, self)
}

// RenewedFor is Renewed for opening path. The first time it is the place the
// call was decided about, it must still lead there.
func (b *ReadBoundary) RenewedFor(path string) *ReadBoundary {
	out := b.Renewed()
	lexical, err := b.lexicalPath(path)
	if err != nil {
		return out
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, place := range b.decided {
		if samePath(place.lexical, lexical) {
			out.decided, out.again, out.operation = []*decidedPlace{place}, b.again, b.operation
			b.decided = append(append([]*decidedPlace{}, b.decided[:i]...), b.decided[i+1:]...)
			break
		}
	}
	return out
}
