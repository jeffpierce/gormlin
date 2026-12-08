package filestore

import (
	"errors"
	"fmt"
	"sync/atomic"
)

// fileBound is the whole-file bound every JSON writer and reader checks. It is MaxFileBytes; only
// SetFileBoundForTest changes it, so a test can reach the bound without writing 256 MiB.
var fileBound atomic.Int64

func init() { fileBound.Store(MaxFileBytes) }

// FileBound is the most bytes one JSON file may hold on disk, for its writer and its reader alike.
func FileBound() int { return int(fileBound.Load()) }

// SetFileBoundForTest lowers the whole-file bound until the returned restore is called. Tests only: the bound is
// process-wide, so a test that calls it must not run in parallel with one that reads or writes files.
func SetFileBoundForTest(n int) (restore func()) {
	old := fileBound.Swap(int64(n))
	return func() { fileBound.Store(old) }
}

// ErrOverFileBound matches every refusal for size: a write refused before anything reached the disk, or a file a
// reader found over the bound.
var ErrOverFileBound = errors.New("over the file bound")

// FileBoundError is one JSON file refused for size. For a write, Bytes is the whole file the writer would have put on
// disk (the body and the newline that ends it). For a read, Bytes is what was read before stopping, one past the
// bound: the file holds at least that many.
type FileBoundError struct {
	File  string
	Bytes int64
	Bound int64
	Read  bool
}

func (e *FileBoundError) Error() string {
	if e.Read {
		return fmt.Sprintf("%s is over the %d-byte file bound", e.File, e.Bound)
	}
	return fmt.Sprintf("%s would be %d bytes on disk, over the %d-byte file bound", e.File, e.Bytes, e.Bound)
}

// Is makes errors.Is(err, ErrOverFileBound) true for every FileBoundError.
func (e *FileBoundError) Is(target error) bool { return target == ErrOverFileBound }
