//go:build windows

package pathid

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// localHops walks every path a read the operator has not seen will open:
// following a link here can open a network share on its own.
var localHops = rootHops(IsNetworkPath)

// IsNetworkPath reports a Windows path on another machine: a UNC share
// (\\host\share, \\?\UNC\host\share), a device namespace path (\\.\, which
// reaches named pipes on other machines too) or a drive letter mapped to a
// share. Asking a drive letter's type reads the local mapping and contacts
// nothing.
func IsNetworkPath(path string) bool {
	switch {
	case strings.HasPrefix(path, `\\?\UNC\`), strings.HasPrefix(path, `\??\UNC\`), strings.HasPrefix(path, `\\.\`):
		return true
	case strings.HasPrefix(path, `\\?\`), strings.HasPrefix(path, `\??\`):
		return IsNetworkPath(path[4:])
	case strings.HasPrefix(path, `\\`):
		return true
	}
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return false
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return true
	}
	return windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
