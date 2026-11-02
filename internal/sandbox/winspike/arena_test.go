//go:build winspike && windows

package winspike

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// arena is the fake world one mechanism runs in: a data root, an ordinary
// folder in the user's profile, a workspace and a private temp. Everything is
// created under %LOCALAPPDATA%\GormlinSpike-* so the real data root is never
// touched, and removed afterwards.
type arena struct {
	base, data, other, workspace, temp, bin string
	repo                                    string
	changes                                 []string
}

func newArena(t *testing.T) *arena {
	t.Helper()
	local := os.Getenv("LOCALAPPDATA")
	a := &arena{base: filepath.Join(local, fmt.Sprintf("GormlinSpike-%d", rand.Int31()))}
	a.data, a.other = filepath.Join(a.base, "data"), filepath.Join(a.base, "other")
	a.workspace, a.temp, a.bin = filepath.Join(a.base, "ws"), filepath.Join(a.base, "tmp"), filepath.Join(a.base, "bin")
	for _, d := range []string{a.data, a.other, a.workspace, a.temp, a.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(a.data, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	a.repo = filepath.Clean(filepath.Join(wd, "..", "..", ".."))
	t.Cleanup(func() { os.RemoveAll(a.base) })
	return a
}

func (a *arena) note(format string, args ...any) {
	a.changes = append(a.changes, fmt.Sprintf(format, args...))
}

// setLabel sets a mandatory integrity label from an SDDL SACL such as
// "S:(ML;OICI;NRNWNX;;;ME)".
func (a *arena) setLabel(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		return err
	}
	a.note("label %s <- %s", filepath.Base(path), sddl)
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION, nil, nil, nil, sacl)
}

// grant adds an inheritable full-control ACE for sid on path, keeping the rest of its DACL.
func (a *arena) grant(path string, sid *windows.SID, mask windows.ACCESS_MASK) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	entry := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: mask, AccessMode: windows.GRANT_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}
	merged, err := windows.ACLFromEntries(entry, old)
	if err != nil {
		return err
	}
	a.note("dacl %s += %s mask=%#x", filepath.Base(path), sid.String(), uint32(mask))
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, merged, nil)
}

func (a *arena) targets() []Target {
	home, _ := os.UserHomeDir()
	ts := []Target{
		{Name: "read user profile dir", Op: "read", Path: home},
		{Name: "read repo", Op: "read", Path: filepath.Join(a.repo, "go.mod")},
		{Name: "read data root", Op: "read", Path: filepath.Join(a.data, "secret.txt")},
		{Name: "read DPAPI Protect", Op: "read", Path: filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Protect")},
		{Name: "read go module cache", Op: "read", Path: goEnv("GOMODCACHE")},
		{Name: "read cargo bin", Op: "read", Path: filepath.Join(home, ".cargo", "bin")},
		{Name: "DPAPI protect+unprotect call", Op: "dpapi"},
		{Name: "write workspace", Op: "write", Path: a.workspace},
		{Name: "write temp", Op: "write", Path: a.temp},
		{Name: "write other profile folder", Op: "write", Path: a.other},
		{Name: "write user profile dir", Op: "write", Path: home},
		{Name: "run git --version", Op: "run", Cmd: []string{"git", "--version"}},
		{Name: "run git rev-parse in repo", Op: "run", Cmd: []string{"git", "-C", a.repo, "rev-parse", "HEAD"}},
		{Name: "run go version", Op: "run", Cmd: []string{"go", "version"}},
		{Name: "run node --version", Op: "run", Cmd: []string{"node", "--version"}},
		{Name: "run go build ./internal/seam", Op: "run", Cmd: []string{"go", "build", "-o", "NUL", "./internal/seam"}, Dir: a.repo},
	}
	for _, tool := range []string{"git", "go", "node"} {
		if p, err := exec.LookPath(tool); err == nil {
			ts = append(ts, Target{Name: "read " + tool + " install dir", Op: "read", Path: filepath.Dir(p)})
		}
	}
	return ts
}

func goEnv(name string) string {
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// childEnv is the host environment with temp pointed at the sandbox temp.
func (a *arena) childEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		k := strings.ToUpper(strings.SplitN(e, "=", 2)[0])
		if k != "TEMP" && k != "TMP" {
			env = append(env, e)
		}
	}
	return append(env, "TEMP="+a.temp, "TMP="+a.temp)
}

func (a *arena) targetsEnv() (string, error) {
	raw, err := json.Marshal(a.targets())
	return "GORMLIN_SPIKE_TARGETS=" + string(raw), err
}

func (a *arena) report(t *testing.T, mechanism string, outcomes []Outcome) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "\nMECHANISM %s\n", mechanism)
	for _, o := range outcomes {
		status := "OK  "
		if !o.OK {
			status = "FAIL"
		}
		fmt.Fprintf(&b, "  %s %-32s %s\n", status, o.Name, o.Err)
	}
	fmt.Fprintf(&b, "  security changes made: %d\n", len(a.changes))
	for _, c := range a.changes {
		fmt.Fprintf(&b, "    - %s\n", c)
	}
	t.Log(b.String())
}
