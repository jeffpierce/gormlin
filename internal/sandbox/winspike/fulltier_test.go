//go:build winspike && windows

package winspike

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// denySID is the spike's stand-in for the fixed Gormlin sandbox SID.
const denySID = "S-1-5-21-1914742155-3093536741-2412360190-1110"

// deny adds an inheritable deny ACE for sid on path, keeping the rest of its DACL.
func (a *arena) deny(path string, sid *windows.SID, mask windows.ACCESS_MASK) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	entry := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: mask, AccessMode: windows.DENY_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}
	merged, err := windows.ACLFromEntries(entry, old)
	if err != nil {
		return err
	}
	a.note("dacl %s += DENY %s mask=%#x", filepath.Base(path), sid.String(), uint32(mask))
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, merged, nil)
}

// fullTierToken restricts the process token with every SID it already holds
// plus sandboxSID, so the second access check passes wherever the first does,
// except where an ACE denies sandboxSID.
func fullTierToken(t *testing.T, sandboxSID *windows.SID) windows.Token {
	t.Helper()
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT, &tok); err != nil {
		t.Fatal(err)
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	groups, err := tok.GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}
	restrict := []windows.SIDAndAttributes{{Sid: u.User.Sid}, {Sid: sandboxSID}}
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
		t.Fatalf("CreateRestrictedToken: %v", err)
	}
	return out
}

// (d) Full tier: a token restricted by its own SIDs plus a Gormlin SID, and an
// inheritable deny ACE for that SID on the data root. Writes are unlimited.
func TestSpikeFullTierDenySID(t *testing.T) {
	a := newArena(t)
	sid, err := windows.StringToSid(denySID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.deny(a.data, sid, 0x1F01FF); err != nil {
		t.Fatal(err)
	}
	tok := fullTierToken(t, sid)
	defer tok.Close()
	out, err := a.runWithToken(tok)
	if err != nil {
		a.report(t, "d: full tier deny SID", []Outcome{{Name: "probe child could not run", Err: err.Error()}})
		return
	}
	a.report(t, "d: full tier, token restricted by its own SIDs + Gormlin SID, deny ACE on data root", out)
}

// Launching pwsh (a Store App Execution Alias) directly under each token, the
// way Gormlin's launcher starts the default runtime.
func TestSpikePwshDirect(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	sid, _ := windows.StringToSid(denySID)
	low := primaryCopy(t)
	defer low.Close()
	lowSid, _ := windows.StringToSid("S-1-16-4096")
	type tokenMandatoryLabel struct{ Label windows.SIDAndAttributes }
	label := tokenMandatoryLabel{windows.SIDAndAttributes{Sid: lowSid, Attributes: windows.SE_GROUP_INTEGRITY}}
	if err := windows.SetTokenInformation(low, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), uint32(unsafe.Sizeof(label))+windows.GetLengthSid(lowSid)); err != nil {
		t.Fatal(err)
	}
	full := fullTierToken(t, sid)
	defer full.Close()
	for name, tok := range map[string]windows.Token{"low": low, "full": full} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", "Write-Output pwsh-ok; git --version")
		cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(tok), HideWindow: true}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		cancel()
		t.Logf("pwsh direct under %s token (%s): err=%v stdout=%q stderr=%q", name, pwsh, err, stdout.String(), stderr.String())
	}
}
