//go:build !windows

package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// linkedNames is a file with several names. These systems do not list the
// names of a file, so they are counted where they are found.
type linkedNames struct {
	path  string
	names uint64
	found map[string]bool
	// signIns: only seen in places of Reach.SignIns.
	signIns bool
}

type linkedFiles map[pathid.FileID]*linkedNames

func (c *linkCheck) add(files linkedFiles, file pathid.LinkedFile, root string, signIns bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := files[file.ID]
	if known == nil {
		known = &linkedNames{path: file.Path, found: map[string]bool{}, signIns: signIns}
		files[file.ID] = known
	}
	known.names, known.signIns = file.Names, known.signIns && signIns
	// The identity of a folder and the name listed in it count each name once,
	// also where two spellings lead to one folder. A root that is itself a file
	// may be spelled in another way than it is listed, so it is not counted.
	if folder, err := os.Stat(filepath.Dir(file.Path)); err == nil && file.Path != root {
		if stat, ok := folder.Sys().(*syscall.Stat_t); ok {
			known.found[fmt.Sprintf("%x:%x/%s", stat.Dev, stat.Ino, filepath.Base(file.Path))] = true
		}
	}
}

// withNamesElsewhere leaves out the files whose names were all found.
func (f linkedFiles) withNamesElsewhere() linkedFiles {
	for id, file := range f {
		if uint64(len(file.found)) >= file.names {
			delete(f, id)
		}
	}
	return f
}

// run lists the protected files with a name elsewhere, and only when there is
// one, looks for that name where commands may read.
func (c *linkCheck) run() error {
	places := append(slices.Clone(c.closed), c.SignIns...)
	// Outer places first: what lies in them is then done.
	slices.SortStableFunc(places, func(a, b string) int { return cmp.Compare(len(a), len(b)) })
	outside, files, walk := c.otherFilesystems(), linkedFiles{}, c.walk()
	defer func() { c.entries += walk.Entries }()
	var done []string
	for _, place := range places {
		if c.covered(done, place) || outside(place) {
			continue
		}
		signIns := !c.covered(c.closed, place)
		walk.Skip = func(dir string) bool { return !c.covered([]string{place}, dir) }
		err := walk.Files(place, func(file pathid.LinkedFile) error {
			c.add(files, file, place, signIns)
			return nil
		})
		if errors.Is(err, pathid.ErrLinkLimit) {
			return c.tooLarge(place)
		}
		if err != nil {
			return err
		}
		done = append(done, place)
	}
	return c.search(files.withNamesElsewhere())
}

// tooLarge decides when the protected places hold more than the limit. A place
// outside the project and the added folders can be Gormlin's own data or a
// browser profile, and must not end Project mode by its size: when every file
// commands may read has all its names there, none is a protected file.
func (c *linkCheck) tooLarge(place string) error {
	refusal := &LinkRefusal{"protected_places_too_large", place, fmt.Sprintf("Project mode looks for other names (hard links) of the files it keeps closed, and stopped in \"%s\": the protected places hold more than %d entries, or took longer than %s. If one of your Deny rules covers a very large folder, deny a smaller one, or use Full mode", place, maxLinkEntries, maxLinkTime)}
	if underAny(c.own, place) {
		return refusal
	}
	files := linkedFiles{}
	err := c.readable(true, func(file pathid.LinkedFile, root string) error {
		c.add(files, file, root, false)
		return nil
	})
	if errors.Is(err, pathid.ErrLinkLimit) || err == nil && len(files.withNamesElsewhere()) > 0 {
		return refusal
	}
	return err
}

// search goes through what commands may read for another name of the files.
func (c *linkCheck) search(files linkedFiles) error {
	c.elsewhere = len(files)
	if len(files) == 0 {
		return nil
	}
	path, protected := "", []string{}
	for id, file := range files {
		path = max(path, file.path)
		if !file.signIns {
			protected = append(protected, fmt.Sprint(id))
		}
	}
	slices.Sort(protected)
	key := strings.Join(append(protected, c.Programs...), "|")
	_, searched := searchedPrograms.Load(key)
	err := c.readable(len(protected) > 0 && !searched, func(found pathid.LinkedFile, _ string) error {
		file := files[found.ID]
		if file == nil || c.isClosed(found.Path) || file.signIns && !underAny(c.own, found.Path) {
			return nil
		}
		return refuseReadable(file.path, found.Path)
	})
	if errors.Is(err, pathid.ErrLinkLimit) {
		return &LinkRefusal{"protected_file_names_unproven", path, fmt.Sprintf("Project mode keeps \"%s\" closed, but the same file has another name (a hard link), and the folders commands may read hold too much to look for it there (more than %d entries, or %s). Make the protected file a separate one: copy it, delete the original and give the copy its name. Then try again, or use Full mode", path, maxLinkEntries, maxLinkTime)}
	}
	if err == nil {
		searchedPrograms.Store(key, true)
	}
	return err
}

// readable gives found the files with several names that commands may read.
func (c *linkCheck) readable(programs bool, found func(pathid.LinkedFile, string) error) error {
	roots := slices.Clone(c.own)
	if programs {
		roots = append(roots, c.Programs...)
	}
	walk := c.walk()
	walk.Skip = c.isClosed
	defer func() { c.entries += walk.Entries }()
	var done []string
	for _, root := range roots {
		if root == "" || underAny(done, root) {
			continue
		}
		if err := walk.Files(root, func(file pathid.LinkedFile) error { return found(file, root) }); err != nil {
			return err
		}
		done = append(done, root)
	}
	return nil
}

// closedByOther reports that another user keeps path closed. This user's
// commands could not have closed it, nor made a link to or in it.
func closedByOther(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) != os.Geteuid()
}
