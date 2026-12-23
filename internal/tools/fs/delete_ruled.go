package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Where path rules decide a delete, nothing goes but what they were asked about.
// An os.Root follows a link that stays inside it, so the folder that holds an
// entry is opened as itself, and not by a name with several parts.

// changed is why the delete stops before it removed anything.
func (p *deletePlan) changed() error {
	if p.folder.rules {
		if now, err := p.root.Lstat(p.leaf); err != nil || !os.SameFile(now, p.entries[0].info) || !p.stillThere() {
			return p.folder.refuse(p.folder.dir.Replaced(p.rawPath))
		}
	}
	return errDeleteTargetChanged
}

// removeChecked removes the folder checkInside looked into: what is in it by its
// own handle, then its name, which goes only when the folder there is empty.
func (p *deletePlan) removeChecked() (int, error) {
	for attempt := 1; ; attempt++ {
		folder, err := p.root.OpenRoot(p.leaf)
		if err != nil {
			return -1, p.root.RemoveAll(p.leaf) // it cannot be read, so it goes only when it is empty
		}
		self, err := folder.Lstat(".")
		if err != nil || !os.SameFile(self, p.entries[0].info) {
			_ = folder.Close()
			if attempt == 1 {
				return 0, p.changed()
			}
			return -1, errDeleteTargetChanged
		}
		err = emptyFolder(folder)
		_ = folder.Close()
		if err == nil {
			err = p.root.Remove(p.leaf)
		}
		if err == nil || attempt == 3 { // a program can still write in it
			return -1, err
		}
	}
}

func emptyFolder(folder *os.Root) error {
	self, err := folder.Open(".")
	if err != nil {
		return err
	}
	names, err := self.Readdirnames(-1)
	_ = self.Close()
	for _, name := range names {
		if err := folder.RemoveAll(name); err != nil {
			return err
		}
	}
	return err
}

// removeListed removes the entries shown in the approval and no others.
func (p *deletePlan) removeListed(ctx context.Context) (removed int, err error) {
	seen := map[string]os.FileInfo{}
	for _, entry := range p.entries {
		seen[entry.name] = entry.info
	}
	above, folder := ".", p.root
	leave := func() {
		if folder != p.root {
			_ = folder.Close()
		}
		above, folder = ".", p.root
	}
	defer func() { leave() }()
	stop := func() (int, error) {
		if removed == 0 {
			return 0, p.changed()
		}
		return removed, errDeleteTargetChanged
	}
	for i := len(p.entries) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		entry := p.entries[i]
		if dir := filepath.Dir(entry.name); dir != above {
			leave()
			if dir != "." {
				if folder = openListed(p.root, dir, seen); folder == nil {
					folder = p.root
					return stop()
				}
				above = dir
			}
		}
		name := filepath.Base(entry.name)
		info, err := folder.Lstat(name)
		if err != nil || !sameDeleteEntry(entry.info, info) {
			return stop()
		}
		if err := folder.Remove(name); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// openListed opens the folder at path one name at a time, nil when one of them
// is not the folder seen there.
func openListed(root *os.Root, path string, seen map[string]os.FileInfo) *os.Root {
	at, reached := root, ""
	for _, name := range strings.Split(path, string(filepath.Separator)) {
		reached = filepath.Join(reached, name)
		next, err := at.OpenRoot(name)
		if at != root {
			_ = at.Close()
		}
		if err != nil {
			return nil
		}
		at = next
		if self, err := at.Lstat("."); err != nil || seen[reached] == nil || !os.SameFile(self, seen[reached]) {
			_ = at.Close()
			return nil
		}
	}
	return at
}
