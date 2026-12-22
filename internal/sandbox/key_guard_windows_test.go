//go:build windows

package sandbox

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/psec"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	registryReadSID = "S-1-15-3-1024-1065365936-1281604716-3511738428-1654721687-432734479-3232135806-4053264122-3456934681"
	keyBody         = "(A;OICI;KA;;;SY)(A;OICI;KA;;;BA)"
)

// scratchKey is a throwaway key shaped like HKCU\Environment, with a fake
// value. No test touches the real one.
func scratchKey(t *testing.T, sddl string) string {
	t.Helper()
	name := fmt.Sprintf(`Software\GormlinTest%d`, time.Now().UnixNano())
	key, _, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, name) })
	defer key.Close()
	if err := key.SetStringValue("FAKE_API_KEY", "not-a-secret"); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;KA;;;" + user.User.Sid.String() + ")" + sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(`CURRENT_USER\`+name, windows.SE_REGISTRY_KEY,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestGuardKeysChangesOnlyAppContainerEntries(t *testing.T) {
	data := t.TempDir()
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, nil))
	key := scratchKey(t, keyBody+"(A;OICI;KR;;;AC)(A;CI;KR;;;"+registryReadSID+")(A;OICI;KR;;;RC)")
	before, err := keySDDL(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := guardKeys([]string{key}, data, log); err != nil {
		t.Fatal(err)
	}
	after, err := keySDDL(key)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("before %s\nafter  %s", before, after)
	want := strings.Replace(before, "(A;OICI;KR;;;AC)", "(XA;OICI;KR;;;AC"+markerCondition+")", 1)
	want = strings.Replace(want, "(A;CI;KR;;;"+registryReadSID+")", "(XA;CI;KR;;;"+registryReadSID+markerCondition+")", 1)
	if after != want {
		t.Fatalf("changed more or less than the two app-container entries: want %s", want)
	}
	if !strings.Contains(logs.String(), before) || !strings.Contains(logs.String(), "new_sddl=") {
		t.Fatalf("log lacks the old and new permissions: %s", logs.String())
	}
	logs.Reset()
	if err := guardKeys([]string{key}, data, log); err != nil || logs.Len() != 0 {
		t.Fatalf("a closed key was written again: %v %s", err, logs.String())
	}

	if err := RestoreRegistryKey(key, data); err != nil {
		t.Fatal(err)
	}
	if now, _ := keySDDL(key); now != before {
		t.Fatalf("restored %s, want %s", now, before)
	}
	// Without the saved copy only the condition goes.
	if err := guardKeys([]string{key}, data, log); err != nil {
		t.Fatal(err)
	}
	if err := RestoreRegistryKey(key, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if now, _ := keySDDL(key); now != before {
		t.Fatalf("restored without the saved copy %s, want %s", now, before)
	}
}

func TestGuardKeysLeavesOtherKeysAlone(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	key := scratchKey(t, keyBody+"(A;OICI;KR;;;RC)")
	before, _ := keySDDL(key)
	data := t.TempDir()
	if err := guardKeys([]string{key, key + "Missing"}, data, log); err != nil {
		t.Fatal(err)
	}
	if after, _ := keySDDL(key); after != before {
		t.Fatalf("changed %s to %s", before, after)
	}
	if _, err := os.Stat(filepath.Join(data, savedKeysFile)); !os.IsNotExist(err) {
		t.Fatalf("saved permissions for a key it did not change: %v", err)
	}
	open := scratchKey(t, keyBody+"(A;OICI;KR;;;AC)")
	if err := guardKeys([]string{open}, "", log); err == nil {
		t.Fatal("changed a key whose permissions could not be saved")
	}
	if now, _ := keySDDL(open); strings.Contains(now, "XA") {
		t.Fatalf("changed a key whose permissions could not be saved: %s", now)
	}
}

// The check that runs once per start must fail for each way in, and pass only
// for a closed key.
func TestProveKeysClosed(t *testing.T) {
	if err := psec.Supported(); err != nil {
		t.Skip(err)
	}
	token, err := ProjectToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	for name, entry := range map[string]string{"app packages": "(A;OICI;KR;;;AC)", "registryRead capability": "(A;OICI;KR;;;" + registryReadSID + ")"} {
		key := scratchKey(t, keyBody+entry)
		c := &Confiner{GuardedKeys: []string{key}, DataRoot: t.TempDir()}
		err := c.proveKeysClosed(token, log)
		if err == nil || !strings.Contains(err.Error(), "could still read HKCU\\"+key) {
			t.Fatalf("%s: open key passed the check: %v", name, err)
		}
		if err := guardKeys(c.GuardedKeys, c.DataRoot, log); err != nil {
			t.Fatal(err)
		}
		if err := c.proveKeysClosed(token, log); err != nil {
			t.Fatalf("%s: closed key failed the check: %v", name, err)
		}
	}
}

// A refused create leaves a folder; only the recorded one goes, and only while
// it holds no file.
func TestFailedEnvironmentFolderIsSwept(t *testing.T) {
	if err := psec.Supported(); err != nil {
		t.Skip(err)
	}
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	packages := filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages")
	c := &Confiner{DataRoot: t.TempDir()}
	before := environmentFolders(packages)
	if env, err := c.createEnvironment(psec.Spec{Deny: []string{filepath.Join(t.TempDir(), "missing", "child")}}, log); err == nil {
		psec.Close(env)
		t.Skip("this Windows accepts a denied path whose parent is missing")
	}
	recorded, err := readLeftovers(c.DataRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(recorded) != 1 {
		t.Skipf("the refused create left %d folders here (a Store app's child keeps them elsewhere)", len(recorded))
	}
	folder := filepath.Join(packages, recorded[0].Name)
	file := filepath.Join(folder, "AC", "kept.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sweepLeftovers(c.DataRoot, packages, log)
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("swept a folder that holds a file: %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	sweepLeftovers(c.DataRoot, packages, log)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("recorded folder not swept: %v", err)
	}
	// Windows may still be removing the folder of an environment just closed.
	after := environmentFolders(packages)
	for _, folder := range before {
		if time.Since(folder.Created) > time.Minute && !slices.Contains(after, folder) {
			t.Fatalf("another folder went too: %v", folder)
		}
	}
}

// An app container that is not ours keeps reading a closed key.
func TestClosedKeyStaysReadableForOtherAppContainers(t *testing.T) {
	if err := psec.Supported(); err != nil {
		t.Skip(err)
	}
	key := scratchKey(t, keyBody+"(A;OICI;KR;;;AC)")
	if err := guardKeys([]string{key}, t.TempDir(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	project, err := ProjectToken()
	if err != nil {
		t.Fatal(err)
	}
	defer project.Close()
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	for want, token := range map[uint32]windows.Token{1: project, 0: 0} {
		env, err := psec.Create(psec.Spec{})
		if err != nil {
			t.Fatal(err)
		}
		code, err := psec.Run(env, token, reg, windows.ComposeCommandLine([]string{reg, "query", `HKCU\` + key, "/ve"}),
			[]string{"SystemRoot=" + os.Getenv("SystemRoot"), "LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA")}, 30*time.Second)
		psec.Close(env)
		if err != nil || code != want {
			t.Errorf("project token %v: exit %d %v, want %d", token != 0, code, err, want)
		}
	}
}
