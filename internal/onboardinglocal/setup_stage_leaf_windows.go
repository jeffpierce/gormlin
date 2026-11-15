//go:build windows

package onboardinglocal

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (s *windowsSetupStage) openInstaller(access, share, disposition uint32) (windows.Handle, error) {
	name, err := windows.NewNTUnicodeString("OllamaSetup.exe")
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: s.dir, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &oa, &status, nil, 0, share, disposition,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	return h, err
}

func sameInstallerHandle(a, b windows.Handle) bool {
	var left, right windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(a, &left) == nil && windows.GetFileInformationByHandle(b, &right) == nil &&
		left.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) == 0 &&
		right.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) == 0 &&
		left.VolumeSerialNumber == right.VolumeSerialNumber && left.FileIndexHigh == right.FileIndexHigh && left.FileIndexLow == right.FileIndexLow
}

// The writer permits delete sharing so the read-only identity anchor can stay
// open throughout cleanup. The second read-only handle pins the name against
// replacement while the verifier and installer open it.
func (s *windowsSetupStage) createInstaller() (*os.File, error) {
	if s.leaf != nil || s.anchor != 0 || s.pin != 0 || s.dir == 0 {
		return nil, errors.New("setup installer handle unavailable")
	}
	shareAll := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	h, err := s.openInstaller(windows.GENERIC_READ|windows.GENERIC_WRITE, shareAll, windows.FILE_CREATE)
	if err != nil {
		return nil, err
	}
	s.leaf = os.NewFile(uintptr(h), "OllamaSetup.exe")
	if s.leaf == nil {
		windows.CloseHandle(h)
		return nil, errors.New("setup installer handle unavailable")
	}
	s.anchor, err = s.openInstaller(windows.GENERIC_READ, shareAll, windows.FILE_OPEN)
	if err != nil {
		return nil, errors.New("setup installer anchor is unavailable")
	}
	if !sameInstallerHandle(h, s.anchor) {
		windows.CloseHandle(s.anchor)
		s.anchor = 0
		return nil, errors.New("setup installer anchor changed")
	}
	s.pin, err = s.openInstaller(windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN)
	if err != nil {
		return nil, errors.New("setup installer pin is unavailable")
	}
	if !sameInstallerHandle(h, s.pin) {
		windows.CloseHandle(s.pin)
		s.pin = 0
		return nil, errors.New("setup installer pin changed")
	}
	return s.leaf, nil
}

func (s *windowsSetupStage) finishInstallerWrite() error {
	if s.leaf == nil || s.anchor == 0 || s.pin == 0 {
		return errors.New("setup installer handles are incomplete")
	}
	if err := s.leaf.Sync(); err != nil {
		return err
	}
	if err := s.leaf.Close(); err != nil {
		return err
	}
	s.leaf = nil
	// The writer is gone. Add a stricter read-only pin before dropping the old
	// one so neither name identity nor content protection has an unpinned gap.
	strict, err := s.openInstaller(windows.GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_OPEN)
	if err != nil {
		return errors.New("setup installer could not be protected from writes")
	}
	if !sameInstallerHandle(s.anchor, strict) {
		windows.CloseHandle(strict)
		return errors.New("setup installer identity changed before verification")
	}
	s.previousPin, s.pin = s.pin, strict
	if err := windows.CloseHandle(s.previousPin); err != nil {
		return err
	}
	s.previousPin = 0
	return nil
}

func (s *windowsSetupStage) cleanupInstaller() error {
	if s.leaf == nil && s.anchor == 0 && s.pin == 0 && s.previousPin == 0 {
		return nil
	}
	// Retain an original open file handle while dropping the name pin; this
	// prevents the original file identity from being recycled during re-open.
	identity := s.anchor
	if identity == 0 && s.leaf != nil {
		identity = windows.Handle(s.leaf.Fd())
	}
	if identity == 0 {
		return errors.New("setup installer identity is unavailable")
	}
	if s.pin != 0 {
		if err := windows.CloseHandle(s.pin); err != nil {
			return err
		}
		s.pin = 0
	}
	if s.previousPin != 0 {
		if err := windows.CloseHandle(s.previousPin); err != nil {
			return err
		}
		s.previousPin = 0
	}
	if !s.leafDeleted {
		h, err := s.openInstaller(windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN)
		if err != nil {
			return err
		}
		if !sameInstallerHandle(identity, h) {
			windows.CloseHandle(h)
			return errors.New("setup installer identity changed")
		}
		err = disposeSetupHandle(h)
		if err == nil {
			s.leafDeleted = true
		}
		closeErr := windows.CloseHandle(h)
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if s.leaf != nil {
		if err := s.leaf.Close(); err != nil {
			return err
		}
		s.leaf = nil
	}
	if s.anchor != 0 {
		if err := windows.CloseHandle(s.anchor); err != nil {
			return err
		}
		s.anchor = 0
	}
	return nil
}
