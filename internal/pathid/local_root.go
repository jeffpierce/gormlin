package pathid

import (
	"io/fs"
	"os"
	"path/filepath"
)

// rootHops walks through os.Root handles. An os.Root never follows a link to
// an absolute target or out of its folder on its own, so a link swapped in
// after the walk looked at an entry fails the open instead of being followed.
func rootHops(isNetwork func(string) bool) *hopOps {
	return &hopOps{
		openVolume: func(volume string) (hopDir, error) {
			held, err := os.OpenRoot(volume + string(filepath.Separator))
			if err != nil {
				return nil, err
			}
			return &rootDir{root: held}, nil
		},
		isNetwork: isNetwork,
	}
}

type rootDir struct{ root *os.Root }

func (d *rootDir) Lstat(name string) (fs.FileInfo, error) { return d.root.Lstat(name) }
func (d *rootDir) Readlink(name string) (string, error)   { return d.root.Readlink(name) }
func (d *rootDir) Open(name string) (*os.File, error)     { return d.root.Open(name) }
func (d *rootDir) Close() error                           { return d.root.Close() }

func (d *rootDir) OpenDir(name string, expected fs.FileInfo) (hopDir, error) {
	sub, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := sub.Stat(".")
	if err != nil {
		_ = sub.Close()
		return nil, err
	}
	// os.Root may follow a relative link within its root. Refuse any
	// replacement of an entry the hop walk saw as a plain directory.
	if !os.SameFile(expected, opened) {
		_ = sub.Close()
		return nil, ErrPathChanged
	}
	return &rootDir{root: sub}, nil
}

func (d *rootDir) Final() (string, error) {
	self, err := d.root.Open(".")
	if err != nil {
		return "", err
	}
	defer self.Close()
	return FinalPath(self)
}
