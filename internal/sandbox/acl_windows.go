//go:build windows

package sandbox

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// sandboxSID restricts full-tier children's tokens; the data root carries a
// deny ACE for it. It is fixed so that ACE keeps working across runs.
const sandboxSID = "S-1-5-21-1914742155-3093536741-2412360190-1110"

// ace is one inheritable ACE as SDDL fields: type, rights and trustee.
type ace struct{ typ, rights, sid string }

var (
	// lowWrite lets a Low-integrity child write the folder and what it holds.
	lowWrite = ace{"ML", "NW", "LW"}
	// noReadUp stops anything below Medium integrity reading, writing or running it.
	noReadUp = ace{"ML", "NRNWNX", "ME"}
	// denySandbox denies every right to the full tier's restricting SID.
	denySandbox = ace{"D", "FA", sandboxSID}
)

func (a ace) sddl() string {
	part := "D:"
	if a.typ == "ML" {
		part = "S:"
	}
	return part + "(" + a.typ + ";OICI;" + a.rights + ";;;" + a.sid + ")"
}

// holds reports whether path already carries a, explicit or inherited.
func (a ace) holds(path string) (bool, error) {
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if a.typ == "ML" {
		info = windows.LABEL_SECURITY_INFORMATION
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info)
	if err != nil {
		return false, err
	}
	for _, s := range strings.Split(sd.String(), "(")[1:] {
		f := strings.Split(strings.SplitN(s, ")", 2)[0], ";")
		if len(f) == 6 && f[0] == a.typ && strings.Contains(f[1], "OI") && strings.Contains(f[1], "CI") &&
			!strings.Contains(f[1], "IO") && sameRights(f[2], a.rights) && strings.EqualFold(f[5], a.sid) {
			return true, nil
		}
	}
	return false, nil
}

// ensure puts a on path unless it is there. Windows propagates it to every
// file already under path, so the first call on a large tree takes a while.
// It reports whether it changed path.
func (a ace) ensure(path string) (bool, error) {
	ok, err := a.holds(path)
	if err != nil {
		return false, fmt.Errorf("read security of %q: %w", path, err)
	}
	if ok {
		return false, nil
	}
	if err := a.set(path); err != nil {
		return false, fmt.Errorf("set %s on %q: %w", a.sddl(), path, err)
	}
	return true, nil
}

func (a ace) set(path string) error {
	if a.typ == "ML" {
		sd, err := windows.SecurityDescriptorFromString(a.sddl())
		if err != nil {
			return err
		}
		sacl, _, err := sd.SACL()
		if err != nil {
			return err
		}
		return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION, nil, nil, nil, sacl)
	}
	sid, err := windows.StringToSid(a.sid)
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	entry := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: 0x1F01FF, AccessMode: windows.DENY_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}
	merged, err := windows.ACLFromEntries(entry, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, merged, nil)
}

// sameRights compares SDDL right strings as sets of two-letter codes; Windows
// may print them in another order than they were written.
func sameRights(a, b string) bool {
	set := func(s string) map[string]bool {
		out := map[string]bool{}
		for i := 0; i+2 <= len(s); i += 2 {
			out[s[i:i+2]] = true
		}
		return out
	}
	x, y := set(a), set(b)
	if len(x) != len(y) || len(a)%2 != 0 || len(b)%2 != 0 {
		return false
	}
	for k := range x {
		if !y[k] {
			return false
		}
	}
	return true
}
