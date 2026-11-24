//go:build windows

package downloadfolder

import "golang.org/x/sys/windows"

// Default is the user's Downloads known folder (it follows a relocated folder).
func Default() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_CREATE)
}
