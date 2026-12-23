//go:build !windows

package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// rename moves the entry name to the folder to. Unix renames a name, not an
// open file, so the entry is confirmed after it moved and put back when it is
// not the one checked. An overwrite is first renamed inside its own folder,
// so nothing is replaced before that.
func (d *DirHandle) rename(name, raw string, verdict ReadVerdict, to *DirHandle, toName string, overwrite bool, only os.FileInfo) (ReadVerdict, error) {
	checked, err := d.root.Lstat(name)
	if err != nil {
		return verdict, err
	}
	// A link moves as itself: what it leads to is checked when it is read.
	if checked.Mode().IsRegular() || checked.IsDir() {
		// Held open until the move is confirmed, so its identity is not reused.
		if d.boundary == nil {
			verdict.checked = checked
		}
		file, opened, err := d.OpenFile(name, raw, verdict)
		switch {
		case file != nil:
			defer file.Close()
			if checked, err = file.Stat(); err != nil {
				return verdict, err
			}
		case d.boundary != nil || !errors.Is(err, fs.ErrPermission):
			return opened, err // Full moves a file it may not read as well
		}
	}
	if only != nil && !os.SameFile(only, checked) {
		return replacedVerdict(raw, verdict.Path, notTheGivenFile), nil
	}
	if refused, carries := d.boundary.refuseCarrying(checked, raw, verdict.Path, false); carries {
		return refused, nil
	}
	var placed []placedCredential
	if !checked.Mode().IsRegular() {
		placed = d.boundary.placedCredentials()
	}
	from, err := d.root.Open(".")
	if err != nil {
		return verdict, err
	}
	defer from.Close()
	into, err := to.root.Open(".")
	if err != nil {
		return verdict, err
	}
	defer into.Close()
	failed := func(err error) error {
		return &os.LinkError{Op: "rename", Old: raw, New: to.verdict.Path + "/" + toName, Err: err}
	}

	private := privateMoveName()
	at, atDir, atName := into, to, toName
	if overwrite {
		at, atDir, atName = from, d, private
		err = unix.Renameat(int(from.Fd()), name, int(at.Fd()), atName)
	} else {
		err = renameatNoReplace(int(from.Fd()), name, int(at.Fd()), atName)
	}
	if err != nil {
		return verdict, failed(err)
	}
	// back returns the entry to its folder, under its own name if it is free.
	back := func() string {
		if renameatNoReplace(int(at.Fd()), atName, int(from.Fd()), name) == nil {
			return "it was put back"
		}
		if err := unix.Renameat(int(at.Fd()), atName, int(from.Fd()), private); err != nil {
			return fmt.Sprintf("it could not be put back (%v) and is at %q", err, atDir.verdict.Path+"/"+atName)
		}
		return fmt.Sprintf("it was put back in its folder as %q, because its name was taken", private)
	}
	if moved, err := atDir.root.Lstat(atName); err != nil || !os.SameFile(checked, moved) {
		place := back()
		refused := d.changed(raw, verdict.Path, "the entry that moved is not the file checked: it was replaced between the check and the move; "+place)
		refused.Reason += "; another file was in its place, and " + place
		return refused, nil
	}
	if class := displaced(placed); class != "" {
		return carriedVerdict(raw, verdict.Path, class, "a credential location ("+class+") left its place with the entry; "+back()), nil
	}
	if overwrite {
		if err := unix.Renameat(int(from.Fd()), private, int(into.Fd()), toName); err != nil {
			if place := back(); place != "it was put back" {
				return verdict, fmt.Errorf("%w; %s", failed(err), place)
			}
			return verdict, failed(err)
		}
	}
	return verdict, nil
}
