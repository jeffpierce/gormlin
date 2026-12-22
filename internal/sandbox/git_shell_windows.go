//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Git for Windows 2.98 is the first whose shell can start in an app container.
const gitShellMajor, gitShellMinor = 2, 98

// GitShellNotice explains a program that ended in Project mode's sandbox
// because it could not start (0xC0000142), when it is one of Git for Windows'
// own that need its Unix runtime: the shell behind Git hooks, Git's shell
// scripts and Git Bash. It returns no notice for any other program, nor for a
// Git that is new enough.
func GitShellNotice(image string) (notice, version string, err error) {
	folder := filepath.Dir(image)
	if _, err := os.Stat(filepath.Join(folder, "msys-2.0.dll")); err != nil {
		return "", "", nil
	}
	major, minor, patch, err := fileVersion(filepath.Join(folder, "..", "..", "cmd", "git.exe"))
	if errors.Is(err, os.ErrNotExist) {
		return "", "", nil // another product's copy of that runtime
	}
	if err != nil {
		return "", "", fmt.Errorf("read the version of Git for Windows: %w", err)
	}
	version = fmt.Sprintf("%d.%d.%d", major, minor, patch)
	if major > gitShellMajor || major == gitShellMajor && minor >= gitShellMinor {
		return "", version, nil
	}
	return fmt.Sprintf("%s could not start: the shell in Git for Windows %s, which is installed here, does not work in Project mode's sandbox, so Git hooks, Git's own shell scripts and Git Bash do not run. Git for Windows %d.%d or later can. Until it is updated, run this command in Full mode.",
		filepath.Base(image), version, gitShellMajor, gitShellMinor), version, nil
}

func fileVersion(path string) (major, minor, patch uint32, err error) {
	if _, err := os.Stat(path); err != nil {
		return 0, 0, 0, err
	}
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	data := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&data[0])); err != nil {
		return 0, 0, 0, err
	}
	var info *windows.VS_FIXEDFILEINFO
	length := uint32(unsafe.Sizeof(*info))
	if err := windows.VerQueryValue(unsafe.Pointer(&data[0]), `\`, unsafe.Pointer(&info), &length); err != nil {
		return 0, 0, 0, err
	}
	return info.FileVersionMS >> 16, info.FileVersionMS & 0xffff, info.FileVersionLS >> 16, nil
}
