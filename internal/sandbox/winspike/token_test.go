//go:build winspike && windows

package winspike

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var advapi32 = windows.NewLazySystemDLL("advapi32.dll")
var procCreateRestrictedToken = advapi32.NewProc("CreateRestrictedToken")

// runWithToken runs this test binary as the probe child under token and
// returns its outcomes. It uses the token as the process primary token.
func (a *arena) runWithToken(token windows.Token) ([]Outcome, error) {
	env, err := a.targetsEnv()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Dir = a.workspace
	cmd.Env = append(a.childEnv(), env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(token), HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("probe child: %w: %s", err, stderr.String())
	}
	var out []Outcome
	return out, json.Unmarshal(stdout.Bytes(), &out)
}

func primaryCopy(t *testing.T) windows.Token {
	t.Helper()
	var cur windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &cur)
	if err != nil {
		t.Fatal(err)
	}
	defer cur.Close()
	var dup windows.Token
	if err := windows.DuplicateTokenEx(cur, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dup); err != nil {
		t.Fatal(err)
	}
	return dup
}

// (a) A Low-integrity child. The data root is labeled Medium with No-Read-Up,
// so Low cannot read it; workspace and temp are labeled Low so Low can write
// them; everything else is Medium and Low cannot write it.
func TestSpikeLowIntegrity(t *testing.T) {
	a := newArena(t)
	for _, d := range []string{a.workspace, a.temp} {
		if err := a.setLabel(d, "S:(ML;OICI;NW;;;LW)"); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.setLabel(a.data, "S:(ML;OICI;NRNWNX;;;ME)"); err != nil {
		t.Fatal(err)
	}
	tok := primaryCopy(t)
	defer tok.Close()
	low, err := windows.StringToSid("S-1-16-4096")
	if err != nil {
		t.Fatal(err)
	}
	type tokenMandatoryLabel struct{ Label windows.SIDAndAttributes }
	label := tokenMandatoryLabel{windows.SIDAndAttributes{Sid: low, Attributes: windows.SE_GROUP_INTEGRITY}}
	size := uint32(unsafe.Sizeof(label)) + windows.GetLengthSid(low)
	if err := windows.SetTokenInformation(tok, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), size); err != nil {
		t.Fatal(err)
	}
	out, err := a.runWithToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	a.report(t, "a: Low integrity child + Medium No-Read-Up label on data root", out)
}

// restrictedToken builds a WRITE_RESTRICTED token. Writes then need the
// restricting SIDs (a per-sandbox SID and RESTRICTED) to be granted too; reads
// are unaffected. When denyUser is set the user's own SID becomes deny-only,
// which also removes read access that came only through the user's ACEs.
func restrictedToken(t *testing.T, sandboxSID *windows.SID, denyUser bool) windows.Token {
	t.Helper()
	// Restrict the process's own primary token (not a duplicate) so that
	// CreateProcessAsUser needs no SeAssignPrimaryToken privilege.
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT, &tok); err != nil {
		t.Fatal(err)
	}
	defer tok.Close()
	restricted, _ := windows.StringToSid("S-1-5-12")
	// Everyone is restricting too so the child can open NUL and other devices
	// every user may write; that is also why it can write any Everyone-writable path.
	everyone, _ := windows.StringToSid("S-1-1-0")
	restrict := []windows.SIDAndAttributes{{Sid: sandboxSID}, {Sid: restricted}, {Sid: everyone}}
	var disable []windows.SIDAndAttributes
	if denyUser {
		u, err := tok.GetTokenUser()
		if err != nil {
			t.Fatal(err)
		}
		disable = append(disable, windows.SIDAndAttributes{Sid: u.User.Sid})
	}
	var dp *windows.SIDAndAttributes
	if len(disable) > 0 {
		dp = &disable[0]
	}
	var out windows.Token
	const writeRestricted = 0x8
	r, _, err := procCreateRestrictedToken.Call(uintptr(tok), writeRestricted,
		uintptr(len(disable)), uintptr(unsafe.Pointer(dp)), 0, 0,
		uintptr(len(restrict)), uintptr(unsafe.Pointer(&restrict[0])), uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		t.Fatalf("CreateRestrictedToken: %v", err)
	}
	// The token's default DACL names only the user; the restricted access
	// check would then fail on every pipe the child creates. Add the
	// restricting SIDs to it.
	u, err := tok.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	var entries []windows.EXPLICIT_ACCESS
	for _, sid := range []*windows.SID{u.User.Sid, sandboxSID, restricted, everyone} {
		entries = append(entries, windows.EXPLICIT_ACCESS{AccessPermissions: windows.GENERIC_ALL, AccessMode: windows.GRANT_ACCESS,
			Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)}})
	}
	dacl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetTokenInformation(out, windows.TokenDefaultDacl, (*byte)(unsafe.Pointer(&dacl)), uint32(unsafe.Sizeof(dacl))); err != nil {
		t.Fatalf("set default DACL: %v", err)
	}
	return out
}

func runRestricted(t *testing.T, denyUser bool, name string) {
	a := newArena(t)
	sid, err := windows.StringToSid(fmt.Sprintf("S-1-5-21-1000-%d-%d-%d", rand.Int31(), rand.Int31(), 1000+rand.Intn(9000)))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{a.workspace, a.temp} {
		if err := a.grant(d, sid, windows.GENERIC_ALL); err != nil {
			t.Fatal(err)
		}
	}
	tok := restrictedToken(t, sid, denyUser)
	defer tok.Close()
	out, err := a.runWithToken(tok)
	if err != nil {
		a.report(t, name, []Outcome{{Name: "probe child could not run", Err: err.Error()}})
		return
	}
	a.report(t, name, out)
}

// (b) WRITE_RESTRICTED token with a per-sandbox restricting SID granted on workspace+temp.
func TestSpikeWriteRestricted(t *testing.T) {
	runRestricted(t, false, "b1: WRITE_RESTRICTED token, restricting SID granted on workspace+temp")
}

// (b2) The same plus the user's SID as deny-only, the only way a token alone can hide the data root.
func TestSpikeWriteRestrictedUserDenyOnly(t *testing.T) {
	runRestricted(t, true, "b2: WRITE_RESTRICTED token + user SID deny-only")
}
