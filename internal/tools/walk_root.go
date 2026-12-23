package tools

import (
	"os"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// OpenRoot opens the folder the walk starts in. ok is false when it is not the
// one the call was decided about, or no longer where it was.
func (w *WalkRules) OpenRoot() (dir *DirHandle, ok bool, err error) {
	// This way another program can still rename the folder on Windows. It does
	// not go to the network, which a call without a boundary may.
	root, err := pathid.OpenRootLocal(w.root)
	if err != nil {
		root, err = os.OpenRoot(w.root)
	}
	if err != nil {
		return nil, true, err
	}
	self, err := root.Open(".")
	if err == nil {
		ok = w.isRoot(self)
		_ = self.Close()
	}
	if err != nil || !ok {
		_ = root.Close()
		return nil, err != nil, err
	}
	return &DirHandle{root: root, verdict: ReadVerdict{Allowed: true, Path: w.root}}, true, nil
}

// OpenRootFile opens a root that is not a folder.
func (w *WalkRules) OpenRootFile(raw string) (file *os.File, ok bool, err error) {
	if file, err = os.Open(raw); err != nil {
		return nil, true, err
	}
	if !w.isRoot(file) {
		_ = file.Close()
		return nil, false, nil
	}
	return file, true, nil
}

// LookRoot is the metadata of a root that is not a folder.
func (w *WalkRules) LookRoot(raw string) (info os.FileInfo, ok bool, err error) {
	real, info, unnamed := pathid.Look(raw)
	if unnamed != nil {
		if info, err = os.Stat(raw); err != nil {
			return nil, true, err
		}
	}
	return info, w.place.is(real, unnamed, info, w.decidesRoot), nil
}

func (w *WalkRules) isRoot(file *os.File) bool { return w.place.holds(file, w.decidesRoot) }

func (w *WalkRules) decidesRoot() bool { return w.decide(w.root) }

// OpenShown opens a file outside the folders the walk holds open. The rules
// decide about what was opened, by the system's own path for it.
func (w *WalkRules) OpenShown(path string) (file *os.File, ok bool, err error) {
	if file, err = os.Open(path); err != nil {
		return nil, true, err
	}
	real, err := finalPathOf(file)
	if err == nil {
		var info os.FileInfo
		if info, err = file.Stat(); err == nil && w.ShowsLink(real, info) {
			return file, true, nil
		}
	}
	_ = file.Close()
	return nil, false, err
}
