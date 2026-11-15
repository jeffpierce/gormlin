package fs

import (
	"os"

	"golang.org/x/sys/windows"
)

// Preserve owner/group and discretionary permissions on an existing destination.
// Failure aborts before publication; never replace a restricted file with the
// staging directory's inherited, potentially broader permissions.
const metadataCopiesData = false

func preserveMetadata(source, stage string, info os.FileInfo) error {
	flags := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION)
	sd, err := windows.GetNamedSecurityInfo(source, windows.SE_FILE_OBJECT, flags)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	group, _, err := sd.Group()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED != 0 {
		flags |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	} else {
		flags |= windows.UNPROTECTED_DACL_SECURITY_INFORMATION
	}
	return windows.SetNamedSecurityInfo(stage, windows.SE_FILE_OBJECT, flags, owner, group, dacl, nil)
}
