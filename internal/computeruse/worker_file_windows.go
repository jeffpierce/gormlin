//go:build windows

package computeruse

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func secureWorkerDirectory(path string) error { return setWorkerOwnerACL(path) }
func secureWorkerFile(path string) error      { return setWorkerOwnerACL(path) }

func setWorkerOwnerACL(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return fmt.Errorf("current user SID unavailable")
	}
	sid := user.User.Sid.String()
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + sid + ")")
	if err != nil {
		return fmt.Errorf("private ACL creation failed")
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return fmt.Errorf("private ACL extraction failed")
	}
	flags := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("private ACL application failed")
	}
	return nil
}
