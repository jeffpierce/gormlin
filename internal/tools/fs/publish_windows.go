package fs

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func publishFile(source, destination string, overwrite bool) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if overwrite {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err = windows.MoveFileEx(from, to, flags); err != nil {
		return &os.LinkError{Op: "move_file", Old: source, New: destination, Err: err}
	}
	return nil
}

// syncParent has nothing to do on Windows: there is no directory flush, and
// publishFile's MoveFileEx already passes MOVEFILE_WRITE_THROUGH.
func syncParent(string) error { return nil }

// syncFolder only closes the folder: the rename through a handle is written
// through as well (tools.DirHandle.Rename).
func syncFolder(dir *os.File, err error, _ string) error {
	if err == nil {
		_ = dir.Close()
	}
	return nil
}

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// ReplaceFile retains destination DACL, owner and named streams not present in
// the replacement. Do not set IGNORE_MERGE_ERRORS: metadata loss is a failure.
func publishReplacement(stage, destination string, existing bool) error {
	if !existing {
		return publishFile(stage, destination, false)
	}
	target, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	replacement, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return err
	}
	ok, _, callErr := replaceFileW.Call(uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(replacement)), 0, 0, 0, 0)
	if ok == 0 {
		return &publicationUncertain{err: fmt.Errorf("ReplaceFile failed; inspect destination and retained staging path %q before retrying (publication state may have changed): %w", stage, callErr)}
	}
	return nil
}
