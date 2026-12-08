package sandbox

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	lpacRead  = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE
	lpacWrite = lpacRead | windows.FILE_GENERIC_WRITE | windows.DELETE
	lpacDeny  = 0x1F01FF // FILE_ALL_ACCESS
)

// Serialize read/modify/write of a DACL across the host's launches. Each
// cleanup removes only its SID, retaining existing ACEs and other runs' grants.
var lpacACLMutex sync.Mutex
var deleteACE = windows.NewLazySystemDLL("advapi32.dll").NewProc("DeleteAce")

type lpacGrant struct {
	path   string
	handle windows.Handle
	local  bool
	sweep  bool
}

func addLPACACE(path string, sid *windows.SID, rights uint32, inherit, local bool, mode windows.ACCESS_MODE) (lpacGrant, error) {
	lpacACLMutex.Lock()
	defer lpacACLMutex.Unlock()
	h, err := openLPACACL(path, windows.READ_CONTROL|windows.WRITE_DAC)
	if err != nil {
		return lpacGrant{}, err
	}
	grant := lpacGrant{path: path, handle: h, local: local, sweep: local && mode == windows.GRANT_ACCESS}
	if err := grant.add(sid, rights, inherit, mode); err != nil {
		return lpacGrant{}, errors.Join(err, windows.CloseHandle(h))
	}
	return grant, nil
}

func (g lpacGrant) add(sid *windows.SID, rights uint32, inherit bool, mode windows.ACCESS_MODE) error {
	dacl, err := g.dacl()
	if err != nil {
		return err
	}
	if dacl == nil {
		return errors.New("cannot preserve an unrestricted DACL")
	}
	entry := windows.EXPLICIT_ACCESS{
		AccessPermissions: windows.ACCESS_MASK(rights), AccessMode: mode,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}
	if inherit {
		entry.Inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	merged, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{entry}, dacl)
	if err != nil {
		return err
	}
	return g.setDACL(merged)
}

func (g lpacGrant) remove(sid *windows.SID) error {
	lpacACLMutex.Lock()
	defer lpacACLMutex.Unlock()
	_, err := g.removeACE(sid)
	if err == nil && g.sweep {
		err = g.removeNewInheritedACEs(sid)
	}
	return errors.Join(err, windows.CloseHandle(g.handle))
}

func (g lpacGrant) removeACE(sid *windows.SID) (bool, error) {
	dacl, err := g.dacl()
	if err != nil || dacl == nil {
		return false, err
	}
	changed := false
	for index := int(dacl.AceCount) - 1; index >= 0; index-- {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(index), &entry); err != nil {
			return changed, err
		}
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE && entry.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if !(*windows.SID)(unsafe.Pointer(&entry.SidStart)).Equals(sid) {
			continue
		}
		ok, _, err := deleteACE.Call(uintptr(unsafe.Pointer(dacl)), uintptr(index))
		if ok == 0 {
			return changed, fmt.Errorf("remove package ACE: %w", err)
		}
		changed = true
	}
	if changed {
		return true, g.setDACL(dacl)
	}
	return false, nil
}

func (g lpacGrant) dacl() (*windows.ACL, error) {
	sd, err := windows.GetSecurityInfo(g.handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	dacl, _, err := sd.DACL()
	return dacl, err
}

func (g lpacGrant) setDACL(dacl *windows.ACL) error {
	if g.local {
		sd, err := windows.NewSecurityDescriptor()
		if err != nil {
			return err
		}
		if err := sd.SetDACL(dacl, true, false); err != nil {
			return err
		}
		return windows.SetKernelObjectSecurity(g.handle, windows.DACL_SECURITY_INFORMATION, sd)
	}
	return windows.SetSecurityInfo(g.handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
