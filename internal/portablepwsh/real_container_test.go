//go:build windows

package portablepwsh

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// In an AppContainer, the token the Project sandbox is getting, this pwsh
// starts, its child carries the container token, and both end with the job.
// The test grants the container read and execute on the install folder; the
// sandbox must do the same.
func TestRealInstallRunsInAnAppContainer(t *testing.T) {
	m, _, _ := realInstall(t)
	rt, err := m.Ensure(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gormlin.test.%d", time.Now().UnixNano())
	sid := newContainer(t, name)
	work := t.TempDir()
	for path, right := range map[string]string{rt.Dir: "(OI)(CI)(RX)", work: "(OI)(CI)(M)"} {
		if out, err := exec.Command("icacls", path, "/grant", "*"+sid.String()+":"+right).CombinedOutput(); err != nil {
			t.Fatalf("grant %s: %v %s", path, err, out)
		}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	defer windows.TerminateJobObject(job, 1)

	out := filepath.Join(work, "out.txt")
	// PowerShell's own location is not the work folder here: it cannot read the
	// folders above it, which only the sandbox could grant. .NET paths work.
	script := `$d = [Environment]::CurrentDirectory; cmd /c "whoami /groups > groups.txt"; $i = [Diagnostics.ProcessStartInfo]::new("$env:SystemRoot\System32\PING.EXE", '-n 120 127.0.0.1'); $p = [Diagnostics.Process]::Start($i); [IO.File]::WriteAllText("$d\out.tmp", "$($PSVersionTable.PSVersion) $($p.Id) '$PWD'"); [IO.File]::Move("$d\out.tmp", "$d\out.txt"); Start-Sleep 120`
	env := append([]string{"TEMP=" + work, "TMP=" + work, "PATH=" + filepath.Join(os.Getenv("SystemRoot"), "System32")}, rt.HookEnv()...)
	for _, keep := range []string{"SystemRoot", "SystemDrive", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "PATHEXT", "ComSpec"} {
		env = append(env, keep+"="+os.Getenv(keep))
	}
	root := startInContainer(t, sid, job, work, windows.ComposeCommandLine([]string{rt.Pwsh, "-NoProfile", "-NonInteractive", "-Command", script}), env)
	defer windows.CloseHandle(root)

	var raw []byte
	for deadline := time.Now().Add(60 * time.Second); len(raw) == 0; time.Sleep(200 * time.Millisecond) {
		raw, _ = os.ReadFile(out)
		var code uint32
		windows.GetExitCodeProcess(root, &code)
		if len(raw) == 0 && (code != 259 || time.Now().After(deadline)) {
			windows.TerminateJobObject(job, 1)
			t.Fatalf("no answer from the container; pwsh exit code %#x", code)
		}
	}
	t.Logf("answer: %s", raw)
	var version string
	var pid uint32
	if _, err := fmt.Sscan(string(raw), &version, &pid); err != nil {
		t.Fatalf("answer %q: %v", raw, err)
	}
	child, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatalf("open the child: %v", err)
	}
	defer windows.CloseHandle(child)
	var in bool
	if err := isProcessInJob(child, job, &in); err != nil || !in {
		t.Errorf("the child is not in the job: %v", err)
	}
	groups, _ := os.ReadFile(filepath.Join(work, "groups.txt"))
	container := tokenContainer(t, child)
	if container != sid.String() {
		t.Errorf("the child's container is %q, want %s", container, sid)
	}
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatal(err)
	}
	for who, h := range map[string]windows.Handle{"pwsh": root, "child": child} {
		if ev, _ := windows.WaitForSingleObject(h, 10_000); ev != windows.WAIT_OBJECT_0 {
			t.Errorf("%s outlived the job", who)
		}
	}
	t.Logf("pwsh %s; child %d in_job=%v container=%s; low integrity seen by a cmd child: %v", version, pid, in, container, strings.Contains(string(groups), "S-1-16-4096"))
}

func newContainer(t *testing.T, name string) *windows.SID {
	t.Helper()
	userenv := windows.NewLazySystemDLL("userenv.dll")
	n, _ := windows.UTF16PtrFromString(name)
	var sid *windows.SID
	if hr, _, _ := userenv.NewProc("CreateAppContainerProfile").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(n)), 0, 0, uintptr(unsafe.Pointer(&sid))); hr != 0 {
		t.Fatalf("CreateAppContainerProfile: %#x", uint32(hr))
	}
	t.Cleanup(func() { userenv.NewProc("DeleteAppContainerProfile").Call(uintptr(unsafe.Pointer(n))) })
	return sid
}

func startInContainer(t *testing.T, sid *windows.SID, job windows.Handle, dir, commandLine string, env []string) windows.Handle {
	t.Helper()
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		t.Fatal(err)
	}
	defer attrs.Delete()
	caps := struct {
		sid      *windows.SID
		caps     uintptr
		count, _ uint32
	}{sid: sid}
	const securityCapabilities, jobList = 0x20009, 0x2000D
	if err := attrs.Update(securityCapabilities, unsafe.Pointer(&caps), unsafe.Sizeof(caps)); err != nil {
		t.Fatal(err)
	}
	if err := attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		t.Fatal(err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	line, _ := windows.UTF16PtrFromString(commandLine)
	cwd, _ := windows.UTF16PtrFromString(dir)
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW,
		&block[0], cwd, &si.StartupInfo, &pi); err != nil {
		t.Fatalf("CreateProcess in the container: %v", err)
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process
}

func isProcessInJob(process, job windows.Handle, in *bool) error {
	var result int32
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result)))
	if r == 0 {
		return err
	}
	*in = result != 0
	return nil
}

// tokenContainer is the AppContainer SID in process's token, or "".
func tokenContainer(t *testing.T, process windows.Handle) string {
	t.Helper()
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	const tokenAppContainerSid = 31
	buf := make([]byte, 256)
	var n uint32
	if err := windows.GetTokenInformation(token, tokenAppContainerSid, &buf[0], uint32(len(buf)), &n); err != nil {
		t.Fatal(err)
	}
	sid := *(**windows.SID)(unsafe.Pointer(&buf[0]))
	if sid == nil {
		return ""
	}
	return sid.String()
}
