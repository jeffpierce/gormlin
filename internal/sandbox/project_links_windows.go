//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// run goes through what commands may read. Windows lists the names of a file,
// so each file with several names there tells whether one is protected. The
// protected places are not walked: a browser profile or Gormlin's own data can
// hold more files than any project. The sandbox decides by the path a file is
// opened with, not by the file's own permissions.
func (c *linkCheck) run() error {
	c.Write = append(slices.Clone(c.Write), finalPaths(c.Write)...)
	c.closed = append(c.closed, finalPaths(c.closed)...)
	walk := c.walk()
	walk.Skip = c.isClosed
	defer func() { c.entries = walk.Entries }()
	search := func(root string) error {
		err := walk.Files(root, func(file pathid.LinkedFile) error {
			names, err := namesOf(file.Path)
			if errors.Is(err, fs.ErrNotExist) || c.isClosed(file.Path) {
				return nil
			}
			if err != nil {
				return refuseUnlisted(file.Path, err)
			}
			for _, name := range names {
				if c.isClosed(name) {
					return refuseReadable(name, file.Path)
				}
			}
			return nil
		})
		if errors.Is(err, pathid.ErrLinkLimit) {
			return &LinkRefusal{"readable_folders_too_large", root, fmt.Sprintf("Project mode looks in the folders commands may read for other names (hard links) of protected files, and stopped in \"%s\": they hold more than %d entries, or took longer than %s. Try again if this was the first command since the computer started; otherwise use a smaller project or added folder, or Full mode", root, maxLinkEntries, maxLinkTime)}
		}
		return err
	}
	var done []string
	for _, root := range c.own {
		if root == "" || underAny(done, root) {
			continue
		}
		if err := search(root); err != nil {
			return err
		}
		done = append(done, root)
	}
	for _, root := range c.Programs {
		key := root + "|" + strings.Join(c.closed, "|")
		if _, searched := searchedPrograms.Load(key); searched || underAny(done, root) || adminOnly(root) {
			continue
		}
		if err := search(root); err != nil {
			return err
		}
		searchedPrograms.Store(key, true)
	}
	return nil
}

// adminOnly reports a folder of programs where only an administrator can make
// a name for a file.
func adminOnly(root string) bool {
	return slices.ContainsFunc([]string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"}, func(name string) bool { return under(os.Getenv(name), root) })
}

func namesOf(path string) ([]string, error) {
	handle, err := pathid.OpenForNames(path)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	return pathid.LinkPaths(file)
}

// finalPaths spells folders as Windows spells the names of a file: without
// substituted drives. One that is not there has no names to compare.
func finalPaths(folders []string) []string {
	var out []string
	for _, folder := range folders {
		handle, err := pathid.OpenForNames(folder)
		if err != nil {
			continue
		}
		file := os.NewFile(uintptr(handle), folder)
		if path, err := pathid.FinalPath(file); err == nil && !strings.EqualFold(path, folder) {
			out = append(out, path)
		}
		file.Close()
	}
	return out
}

func closedByOther(string) bool { return false }

func systemSignInPlaces([]string) []string { return nil }
