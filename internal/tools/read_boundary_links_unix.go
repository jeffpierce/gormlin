//go:build !windows

package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// The comparison looks at this many entries of the credential locations, and
// for this long, at most; past either the read is refused. Tests lower them.
var (
	maxCredentialEntries = pathid.MaxLinkEntries
	maxCredentialWalk    = pathid.MaxLinkTime
)

type linkKey struct{ dev, ino uint64 }

// linkIndex is every credential file with more than one name, by device and
// inode. Unix cannot list a file's names, so the locations are walked: once
// per call, when the first file with several names is opened.
type linkIndex struct {
	built time.Time // zero: not built
	files map[linkKey]string
	err   error
}

func (b *ReadBoundary) credentialLinkClass(file *os.File) (string, error) {
	conn, err := file.SyscallConn()
	if err != nil {
		return "", err
	}
	var stat unix.Stat_t
	var statErr error
	if err := conn.Control(func(fd uintptr) { statErr = unix.Fstat(int(fd), &stat) }); err != nil {
		return "", err
	}
	if statErr != nil {
		return "", statErr
	}
	if stat.Nlink <= 1 {
		return "", nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Making a link changes the file's ctime: one made since the index was
	// built (with a second for coarse file clocks) needs a new index.
	changed := time.Unix(stat.Ctim.Unix())
	if b.links.built.IsZero() || !changed.Before(b.links.built.Add(-time.Second)) {
		b.links = b.indexCredentialLinks()
	}
	if class, ok := b.links.files[linkKey{uint64(stat.Dev), stat.Ino}]; ok {
		return class, nil
	}
	return "", b.links.err
}

// walkCredential walks a credential location through its own open folder,
// which must be the one the boundary was built with: links of the files in
// another folder under its name say nothing about the credentials.
func walkCredential(root credentialRoot, fn fs.WalkDirFunc) error {
	if !root.info.IsDir() {
		// A tool replaces its credential file when it signs in again, so the
		// one there now counts.
		info, err := localFS.stat(root.path)
		if err != nil {
			return fn(root.path, nil, err)
		}
		return fn(root.path, fs.FileInfoToDirEntry(info), nil)
	}
	held, err := localFS.openRoot(root.path)
	if err != nil {
		return fn(root.path, nil, err)
	}
	defer held.Close()
	info, err := held.Lstat(".")
	if err != nil || !os.SameFile(info, root.info) {
		return errors.Join(fmt.Errorf("the credential location %s was replaced while it was compared", root.path), err)
	}
	if err := fn(".", fs.FileInfoToDirEntry(info), nil); err != nil {
		return err
	}
	return walkIn(held, ".", fn)
}

// walkIn is filepath.WalkDir for the folders and files below path in held.
func walkIn(held *os.Root, path string, fn fs.WalkDirFunc) error {
	folder, err := held.Open(path)
	if err != nil {
		return fn(path, nil, err)
	}
	entries, err := folder.ReadDir(-1)
	_ = folder.Close()
	if err != nil {
		return fn(path, nil, err)
	}
	for _, entry := range entries {
		below := filepath.Join(path, entry.Name())
		if err := fn(below, entry, nil); err != nil {
			return err
		}
		if entry.IsDir() {
			if err := walkIn(held, below, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *ReadBoundary) indexCredentialLinks() linkIndex {
	index := linkIndex{built: time.Now(), files: map[linkKey]string{}}
	entries := 0
	seen := map[string]bool{}
	for _, root := range b.credentials {
		if root.info == nil || seen[root.path] {
			continue
		}
		seen[root.path] = true
		index.err = walkCredential(root, func(_ string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // gone since its folder was listed
			}
			if err != nil {
				return err
			}
			if entries++; entries > maxCredentialEntries || time.Since(index.built) > maxCredentialWalk {
				return fmt.Errorf("the credential locations hold more than the comparison's limit (%d entries, %s)", maxCredentialEntries, maxCredentialWalk)
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
				index.files[linkKey{uint64(stat.Dev), stat.Ino}] = root.class
			}
			return nil
		})
		if index.err != nil {
			return index
		}
	}
	return index
}
