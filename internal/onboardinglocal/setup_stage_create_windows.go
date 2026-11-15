//go:build windows

package onboardinglocal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsSetupStage pins the exact created directory and optional known leaf.
// Neither a pathname identity check nor recursive path deletion is used.
type windowsSetupStage struct {
	parents     []windows.Handle
	dir         windows.Handle
	leaf        *os.File
	anchor      windows.Handle
	pin         windows.Handle
	previousPin windows.Handle
	leafDeleted bool
}

func createOwnedSetupStage(path string) (setupStageHandle, string, bool, error) {
	parents, err := pinSetupStageParents(filepath.Dir(path))
	if err != nil {
		return nil, "", false, err
	}
	parent := parents[len(parents)-1]
	stage := &windowsSetupStage{parents: parents}
	name, err := windows.NewNTUnicodeString(filepath.Base(path))
	if err != nil {
		closeSetupStageParents(parents)
		return nil, "", false, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&stage.dir, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.DELETE|windows.SYNCHRONIZE,
		&oa, &status, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_CREATE,
		windows.FILE_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		closeSetupStageParents(parents)
		if errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
			return nil, "", false, os.ErrExist
		}
		return nil, "", false, err
	}
	identity, err := stage.identity()
	if err != nil {
		return stage, "", true, err
	}
	return stage, identity, true, nil
}

func disposeSetupHandle(handle windows.Handle) error {
	deleteFile := byte(1)
	err := windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &deleteFile, 1)
	if err != nil {
		return fmt.Errorf("exact setup resource removal: %w", err)
	}
	return nil
}

func (s *windowsSetupStage) Cleanup() error {
	if err := s.cleanupInstaller(); err != nil {
		return err
	}
	if s.dir != 0 {
		if err := disposeSetupHandle(s.dir); err != nil {
			return err
		}
		if err := windows.CloseHandle(s.dir); err != nil {
			return err
		}
		s.dir = 0
	}
	for len(s.parents) > 0 {
		last := len(s.parents) - 1
		if err := windows.CloseHandle(s.parents[last]); err != nil {
			return err
		}
		s.parents = s.parents[:last]
	}
	return nil
}
