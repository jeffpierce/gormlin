//go:build !windows

package tools

import (
	"errors"
	"fmt"
	"os"
	"sync"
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

// linkIndex is every credential file with more than one name, by device and
// inode. Unix cannot list a file's names, so the locations are walked: once
// per call, when the first file with several names is opened.
type linkIndex struct {
	built time.Time // zero: not built
	files map[pathid.FileID]string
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
	if class, ok := b.links.files[pathid.FileID{Volume: uint64(stat.Dev), File: stat.Ino}]; ok {
		return class, nil
	}
	return "", b.links.err
}

func (b *ReadBoundary) indexCredentialLinks() linkIndex {
	index := linkIndex{built: time.Now(), files: map[pathid.FileID]string{}}
	walk := pathid.LinkWalk{MaxEntries: maxCredentialEntries, MaxTime: maxCredentialWalk}
	seen := map[string]bool{}
	var mu sync.Mutex
	for _, root := range b.credentials {
		if root.info == nil || seen[root.path] {
			continue
		}
		seen[root.path] = true
		index.err = walk.Files(root.path, func(file pathid.LinkedFile) error {
			mu.Lock()
			defer mu.Unlock()
			index.files[file.ID] = root.class
			return nil
		})
		if errors.Is(index.err, pathid.ErrLinkLimit) {
			index.err = fmt.Errorf("the credential locations hold more than the comparison's limit (%d entries, %s)", maxCredentialEntries, maxCredentialWalk)
		}
		if index.err != nil {
			return index
		}
	}
	return index
}
