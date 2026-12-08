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

// JSONFileBytes is the size on disk of the file WriteJSON writes for body: the body and the newline that ends it.
func JSONFileBytes(body []byte) int { return len(body) + len("\n") }

// CheckJSONFile is the writer's half of the bound: it refuses body when the file WriteJSON would write for it is
// over the bound, naming that file's real size. It returns that size. PrepareJSON calls it, and so does every
// precheck that stands in for a WriteJSON (a job envelope's size, a control reservation), so a precheck can't pass
// what the write refuses, and the write can't pass what a reader (CheckFileRead) refuses.
func CheckJSONFile(name string, body []byte) (int, error) {
	size, bound := JSONFileBytes(body), FileBound()
	if size > bound {
		return size, &FileBoundError{File: name, Bytes: int64(size), Bound: int64(bound)}
	}
	return size, nil
}

// ReadLimit is how much a whole-file reader reads at most: one byte past the bound, so CheckFileRead can tell a
// file at the bound from one over it.
func ReadLimit() int64 { return int64(FileBound()) + 1 }

// CheckFileRead is the reader's half of the bound: n bytes read (through ReadLimit) are refused when over it.
func CheckFileRead(name string, n int64) error {
	if bound := FileBound(); n > int64(bound) {
		return &FileBoundError{File: name, Bytes: n, Bound: int64(bound), Read: true}
	}
	return nil
}

// WriteRefusal is err's size refusal when a writer refused a file for being over the bound, and false for any other
// error, a read refusal included. A read refusal's size is the read probe's (the bound plus one), not a file that
// was about to be written, and it says nothing about whether an earlier write was saved.
func WriteRefusal(err error) (*FileBoundError, bool) {
	var bound *FileBoundError
	if !errors.As(err, &bound) || bound.Read {
		return nil, false
	}
	return bound, true
}
