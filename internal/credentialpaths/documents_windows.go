package credentialpaths

import "golang.org/x/sys/windows"

// documentsFolder is where PowerShell looks for the user's settings and
// modules; Windows can have it elsewhere than in the home folder. Tests
// replace it.
var documentsFolder = func() string {
	path, _ := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	return path
}
