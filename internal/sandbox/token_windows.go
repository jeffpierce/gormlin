//go:build windows

package sandbox

import (
	"fmt"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

var procCreateRestrictedToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

// ChildToken builds the primary token a child declared with c is created
// with. The caller closes it once the process exists.
func ChildToken(c seam.ChildConfinement) (windows.Token, error) {
	switch c {
	case seam.ConfineLowIntegrity:
		return lowIntegrityToken()
	case seam.ConfineRestrictedToken:
		return restrictedToken()
	case seam.ConfineProject:
		return projectToken()
	}
	return 0, fmt.Errorf("sandbox: unknown child confinement %q", c)
}

// lowIntegrityToken is a copy of Gormlin's token lowered to Low integrity.
func lowIntegrityToken() (windows.Token, error) {
	var cur windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &cur); err != nil {
		return 0, fmt.Errorf("sandbox: open process token: %w", err)
	}
	defer cur.Close()
	var dup windows.Token
	if err := windows.DuplicateTokenEx(cur, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dup); err != nil {
		return 0, fmt.Errorf("sandbox: duplicate token: %w", err)
	}
	low, err := windows.CreateWellKnownSid(windows.WinLowLabelSid)
	if err != nil {
		dup.Close()
		return 0, fmt.Errorf("sandbox: low integrity SID: %w", err)
	}
	label := windows.Tokenmandatorylabel{Label: windows.SIDAndAttributes{Sid: low, Attributes: windows.SE_GROUP_INTEGRITY}}
	if err := windows.SetTokenInformation(dup, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), label.Size()); err != nil {
		dup.Close()
		return 0, fmt.Errorf("sandbox: lower token to Low integrity: %w", err)
	}
	return dup, nil
}

// restrictedToken restricts Gormlin's own token by every SID it holds plus
// sandboxSID: the second access check passes wherever the first does, except
// on the data root, which denies sandboxSID. Restricting the process's own
// token keeps CreateProcessAsUser free of SeAssignPrimaryTokenPrivilege.
func restrictedToken() (windows.Token, error) {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT, &tok); err != nil {
		return 0, fmt.Errorf("sandbox: open process token: %w", err)
	}
	defer tok.Close()
	user, err := tok.GetTokenUser()
	if err != nil {
		return 0, fmt.Errorf("sandbox: token user: %w", err)
	}
	groups, err := tok.GetTokenGroups()
	if err != nil {
		return 0, fmt.Errorf("sandbox: token groups: %w", err)
	}
	box, err := windows.StringToSid(sandboxSID)
	if err != nil {
		return 0, fmt.Errorf("sandbox: sandbox SID: %w", err)
	}
	restrict := []windows.SIDAndAttributes{{Sid: user.User.Sid}, {Sid: box}}
	for _, g := range groups.AllGroups() {
		if g.Attributes&windows.SE_GROUP_ENABLED == 0 || g.Attributes&(windows.SE_GROUP_USE_FOR_DENY_ONLY|windows.SE_GROUP_INTEGRITY) != 0 {
			continue
		}
		restrict = append(restrict, windows.SIDAndAttributes{Sid: g.Sid})
	}
	var out windows.Token
	r, _, err := procCreateRestrictedToken.Call(uintptr(tok), 0, 0, 0, 0, 0,
		uintptr(len(restrict)), uintptr(unsafe.Pointer(&restrict[0])), uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return 0, fmt.Errorf("sandbox: CreateRestrictedToken: %w", err)
	}
	return out, nil
}
