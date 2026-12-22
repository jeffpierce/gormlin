//go:build windows

package portablepwsh

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// cutFirst breaks the first large answer after 5 MB, as a dropped connection
// would, and counts the requests to github.com.
type cutFirst struct {
	mu     sync.Mutex
	github int
	cut    bool
}

func (c *cutFirst) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(req)
	c.mu.Lock()
	defer c.mu.Unlock()
	if req.URL.Host == "github.com" {
		c.github++
	}
	if err == nil && res.StatusCode == http.StatusOK && !c.cut {
		c.cut = true
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(io.LimitReader(res.Body, 5<<20), brokenReader{}), res.Body}
	}
	return res, err
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// realInstall installs the pinned release for real into a scratch folder with
// a scratch registry key. Opt-in: it downloads about 110 MB from GitHub.
func realInstall(t *testing.T) (*Manager, *lockedLog, string) {
	t.Helper()
	if os.Getenv("GORMLIN_WITNESS_PORTABLE_PWSH") != "1" {
		t.Skip("downloads PowerShell from GitHub; set GORMLIN_WITNESS_PORTABLE_PWSH=1 to run it")
	}
	logs := &lockedLog{}
	m := New(filepath.Join(t.TempDir(), "app data", "pwsh"), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	scratch := fmt.Sprintf(`Software\GormlinTest-%d`, time.Now().UnixNano())
	m.hkcuKey = scratch + `\empty`
	t.Cleanup(func() {
		if err := deleteKeyTree(registry.CURRENT_USER, scratch); err != nil {
			t.Errorf("scratch key: %v", err)
		}
	})
	return m, logs, scratch
}

func (r Runtime) run(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Pwsh, append([]string{"-NoProfile", "-NonInteractive", "-Command"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestRealInstallRecoversSharesAndStartsWithDeniedEnvironment(t *testing.T) {
	m, logs, scratch := realInstall(t)
	transport := &cutFirst{}
	m.client.Transport = transport

	// What a killed Gormlin left, and an earlier version still running.
	stale, old := filepath.Join(m.root, stagingPrefix+"dead"), filepath.Join(m.root, "7.6.10-x64-r1")
	for _, dir := range []string{stale, old} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(stale, "archive.zip"), []byte("half a download"), 0o600)
	ping, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "pwsh.exe"), ping, 0o700); err != nil {
		t.Fatal(err)
	}
	running := exec.Command(filepath.Join(old, "pwsh.exe"), "-n", "120", "127.0.0.1")
	running.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	defer running.Process.Kill()

	var mu sync.Mutex
	notes := map[string]bool{}
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() {
			rt, err := m.Ensure(context.Background(), func(note string) { mu.Lock(); notes[note] = true; mu.Unlock() })
			if err != nil || rt.Dir != m.dir() {
				t.Errorf("ensure: %+v %v", rt, err)
			}
		})
	}
	group.Wait()
	if t.Failed() {
		t.Fatalf("%s", logs)
	}
	if transport.github != 2 {
		t.Errorf("github.com was asked %d times, want 2 (the cut transfer and its repeat)", transport.github)
	}
	for note := range notes {
		t.Logf("progress: %s", note)
	}
	rt, err := m.Ensure(context.Background(), nil)
	if err != nil || transport.github != 2 {
		t.Fatalf("a ready install was not reused: %v, %d requests", err, transport.github)
	}

	m.sweeping.Lock() // wait for the sweeps Ensure started
	m.sweeping.Unlock()
	m.sweep()
	if _, err := os.Stat(stale); err == nil {
		t.Error("the interrupted install is still there")
	}
	if _, err := os.Stat(filepath.Join(old, "pwsh.exe")); err != nil {
		t.Errorf("the running earlier version was removed: %v", err)
	}
	running.Process.Kill()
	running.Wait()
	m.sweep()
	if _, err := os.Stat(old); err == nil {
		t.Error("the unused earlier version is still there")
	}

	// A scratch HKEY_CURRENT_USER whose Environment denies everyone stands in
	// for the sandbox's denied one: PowerShell gives up on it, and starts on
	// the empty key.
	deniedRoot := scratch + `\denied`
	key, _, err := registry.CreateKey(registry.CURRENT_USER, deniedRoot+`\Environment`, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	key.Close()
	setKeyDACL(t, deniedRoot+`\Environment`, "D:P(D;;KR;;;WD)(A;;KA;;;WD)")
	defer setKeyDACL(t, deniedRoot+`\Environment`, "D:P(A;;KA;;;WD)")
	out, err := rt.run(t, []string{hookKeyVariable + "=" + deniedRoot}, "'started'")
	t.Logf("denied Environment, no empty key: err=%v output=%.300q", err, out)
	if err == nil {
		t.Error("control: PowerShell started although HKCU\\Environment was denied")
	}
	out, err = rt.run(t, rt.HookEnv(), `"$($PSVersionTable.PSVersion) $(Test-Path HKCU:\Environment)"; & "$PSHOME\pwsh.exe" -NoProfile -Command '"nested $(Test-Path HKCU:\Environment)"'; (Start-Job { "job $(Test-Path HKCU:\Environment)" } | Receive-Job -Wait)`)
	t.Logf("with the empty key: err=%v output=%q", err, out)
	if want := m.release.Version + " False\r\nnested False\r\njob False"; err != nil || out != want {
		t.Errorf("with the hook: %v %q, want %q", err, out, want)
	}
	if out, err = rt.run(t, nil, `Test-Path HKCU:\Software`); err != nil || out != "True" {
		t.Errorf("without HookEnv the hook must do nothing: %v %q", err, out)
	}
	t.Logf("log:\n%s", logs)
}

func setKeyDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(`CURRENT_USER\`+path, windows.SE_REGISTRY_KEY,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}
