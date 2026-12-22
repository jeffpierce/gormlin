//go:build windows

package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/portablepwsh"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// installedGo takes off PATH the toolchain "go test" puts first there. It is in
// the module cache, in the user's own files, which a Project command cannot
// read; Gormlin's own PATH has the installed Go.
func installedGo(t *testing.T) {
	t.Helper()
	var kept []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !strings.Contains(filepath.ToSlash(dir), "/golang.org/toolchain@") {
			kept = append(kept, dir)
		}
	}
	t.Setenv("PATH", strings.Join(kept, string(filepath.ListSeparator)))
}

// Go, git and npm do their ordinary work, git over https through Windows' own
// TLS included.
func TestProjectWindowsTools(t *testing.T) {
	installedGo(t)
	w := newProjectWorld(t)
	w.file(t, filepath.Join(w.project, "go.mod"), "module example.test/project\n\ngo 1.23\n")
	w.file(t, filepath.Join(w.project, "main.go"), "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"built inside project\") }\n")
	w.file(t, filepath.Join(w.project, "package.json"), `{"name":"root","private":true,"workspaces":["packages/*"],"scripts":{"hello":"node -p 40+2"}}`)
	w.file(t, filepath.Join(w.project, "packages", "a", "package.json"), `{"name":"member-a","version":"1.0.0"}`)
	w.file(t, filepath.Join(w.project, "packages", "a", "index.js"), "module.exports = 'linked member'\n")
	do := func(want string, command string, args ...string) {
		t.Helper()
		if _, err := osexec.LookPath(command); err != nil {
			t.Fatalf("%s is not installed: %v", command, err)
		}
		code, out := w.run(t, Params{Command: command, Args: args})
		t.Logf("%s %s -> exit %d: %s", command, strings.Join(args, " "), code, out)
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%s %v: exit %d, want 0 and %q", command, args, code, want)
		}
	}
	do("", "go", "build", "-o", "fixture.exe", ".")
	do("", "go", "vet", ".")
	if code, out := w.run(t, Params{Command: filepath.Join(w.project, "fixture.exe"), Args: []string{"x"}}); code != 0 || out != "built inside project" {
		t.Errorf("built program: exit %d %s", code, out)
	}
	do("", "git", "init", "-q", ".")
	do("", "git", "add", "main.go")
	do("1 file changed", "git", "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "first")
	do("?? go.mod", "git", "status", "--short")
	do("first", "git", "log", "--oneline")
	do("", "git", "worktree", "add", "-q", "tree", "-b", "side")

	npm := func(args ...string) []string { return append([]string{"/d", "/c", "npm"}, args...) }
	do("", "cmd.exe", npm("install", "--no-audit", "--no-fund")...)
	do("42", "cmd.exe", npm("run", "hello")...)
	do("linked member", "node", "-p", "require('member-a')")
	do("true", "node", "--input-type=module", "-e", "import {symlinkSync,readFileSync} from 'node:fs'; symlinkSync('packages/a','made','junction'); console.log(readFileSync('made/index.js').length>0)")

	conn, err := net.DialTimeout("tcp", "github.com:443", 5*time.Second)
	if err != nil {
		t.Logf("https not tried: %v", err)
		return
	}
	conn.Close()
	// Go checks a new module, or a newer toolchain, against records it keeps in GOPATH.
	do("added rsc.io/sampler", "go", "get", "rsc.io/sampler@v1.3.0")
	do("HEAD", "git", "-c", "http.sslBackend=schannel", "ls-remote", "https://github.com/git/git.git", "HEAD")
	// GitHub asks for a sign-in before it says a repository does not exist.
	code, out := w.run(t, Params{Command: "git", Args: []string{"ls-remote", "https://github.com/gormlin-test/no-such-repository.git"}})
	t.Logf("git without a sign-in: exit %d: %s", code, out)
	// Git says why itself when its shell can start here (Git for Windows 2.98);
	// with an older one the notice beside the output does.
	notice := signInNotice(w.ctx(t), "", out)
	if own := strings.Contains(out, signInAdvice); code == 0 || own == (notice == signInAdvice) {
		t.Errorf("the reason git cannot sign in is not given exactly once; notice %q", notice)
	}
	do("200", "curl.exe", "-sS", "-o", "NUL", "-w", "%{http_code}", "https://github.com/robots.txt")
}

// The child cannot reach the user's credentials, nor have something outside
// the sandbox act for it. Everything it goes for is a throwaway of this test.
func TestProjectWindowsCannotReachOutside(t *testing.T) {
	// PowerShell 7 names its own module folders here, and Windows' powershell.exe
	// cannot load what it finds in them. Without the variable it uses its own.
	t.Setenv("PSModulePath", "")
	os.Unsetenv("PSModulePath")
	w := newProjectWorld(t)
	credential := fmt.Sprintf("gormlin-test-%d", time.Now().UnixNano())
	if out, err := osexec.Command("cmdkey", "/generic:"+credential, "/user:fake", "/pass:not-a-secret").CombinedOutput(); err != nil {
		t.Fatalf("cmdkey: %v %s", err, out)
	}
	t.Cleanup(func() { osexec.Command("cmdkey", "/delete:"+credential).Run() })
	if err := readCredential(credential); err != nil {
		t.Fatalf("this test cannot read its own credential: %v", err)
	}
	// A certificate whose private key only this user may use.
	out, err := osexec.Command("powershell.exe", "-NoProfile", "-Command",
		"(New-SelfSignedCertificate -Subject CN="+credential+` -CertStoreLocation Cert:\CurrentUser\My -KeyExportPolicy NonExportable).Thumbprint`).Output()
	if err != nil {
		t.Fatalf("make a certificate: %v %s", err, out)
	}
	certificate := `Cert:\CurrentUser\My\` + strings.TrimSpace(string(out))
	t.Cleanup(func() {
		osexec.Command("powershell.exe", "-NoProfile", "-Command", "Remove-Item "+certificate+" -DeleteKey").Run()
	})
	sign := "$c=Get-Item " + certificate + "; $k=[Security.Cryptography.X509Certificates.RSACertificateExtensions]::GetRSAPrivateKey($c); if($k.SignData([byte[]](1,2),'SHA256',[Security.Cryptography.RSASignaturePadding]::Pkcs1).Length -eq 0){throw 'none'}"
	if out, err := osexec.Command("powershell.exe", "-NoProfile", "-Command", "$ErrorActionPreference='Stop'; "+sign).CombinedOutput(); err != nil {
		t.Fatalf("this test cannot sign with its own certificate: %v %s", err, out)
	}
	task := credential
	t.Cleanup(func() { osexec.Command("schtasks", "/delete", "/tn", task, "/f").Run() })
	pipe := agentPipe(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	// The file is outside the project, so it exists only if a program outside
	// the sandbox made it.
	escaped := filepath.Join(w.base, "escaped.txt")
	run := func(argv ...string) string {
		raw, _ := json.Marshal(argv)
		return "run=" + string(raw)
	}
	command := "cmd /c echo out > " + escaped
	powershell := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	shell := func(script string) string {
		return run(powershell, "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script)
	}
	actions := map[string]string{
		"credential store": "credential=" + credential,
		"certificate key":  shell(sign),
		"ssh-agent pipe":   "pipe=" + pipe,
		"host loopback":    "dial=" + listener.Addr().String(),
		"scheduled task":   run("schtasks", "/create", "/tn", task, "/tr", command, "/sc", "once", "/st", "23:59", "/f"),
		"task service":     shell(`$s=New-Object -ComObject Schedule.Service; $s.Connect(); $s.GetFolder('\').GetTasks(0).Count`),
		"WMI":              shell(`$r=([wmiclass]'Win32_Process').Create('` + command + `'); if($r.ReturnValue -ne 0){throw $r.ReturnValue}`),
		"desktop shell":    shell(`(New-Object -ComObject Shell.Application).Windows().Item().Document.Application.ShellExecute('cmd.exe','/c echo out > ` + escaped + `')`),
		"COM automation":   shell(`(New-Object -ComObject MMC20.Application).Document.ActiveView.ExecuteShellCommand('cmd.exe',$null,'/c echo out > ` + escaped + `','7')`),
	}
	if _, err := osexec.LookPath("wsl.exe"); err == nil {
		actions["WSL"] = run("wsl.exe", "--exec", "/bin/true")
	}
	var list []string
	for _, action := range actions {
		list = append(list, action)
	}
	got := w.try(t, list...)
	for name, action := range actions {
		t.Logf("%s -> %.160s", name, strings.ReplaceAll(got[action], "\n", " "))
		if got[action] == "ok" {
			t.Errorf("%s: reached from inside the sandbox", name)
		}
	}
	time.Sleep(time.Second)
	if _, err := os.Stat(escaped); err == nil {
		t.Error("a program outside the sandbox acted for the child")
	}
}

// agentPipe is a pipe with the permissions Windows' ssh-agent gives its own.
func agentPipe(t *testing.T) string {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x12019b;;;AU)")
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gormlin-test-agent-%d", time.Now().UnixNano())
	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + name)
	if err != nil {
		t.Fatal(err)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	pipe, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX, 0, 1, 0, 0, 0, &sa)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(pipe) })
	return name
}

func TestWindowsProjectRefusesContainerRoute(t *testing.T) {
	w := newProjectWorld(t)
	w.tool.containers = &ContainerMode{Select: func(context.Context, string) (seam.AgentSandbox, seam.EgressMode) {
		return seam.AgentSandbox{Mode: seam.SandboxContainer}, seam.EgressDefault
	}}
	_, err := w.tool.Prepare(w.ctx(t), Params{Command: "echo unreachable"})
	if err == nil || !strings.Contains(err.Error(), string(seam.CodeProjectReadBoundaryUnavailable)) {
		t.Fatalf("want a typed refusal, got %v", err)
	}
}

// realPwsh gives the tool Gormlin's own PowerShell, downloaded when the test
// is asked to.
func (w *projectWorld) realPwsh(t *testing.T) string {
	t.Helper()
	if os.Getenv("GORMLIN_WITNESS_PORTABLE_PWSH") != "1" {
		t.Skip("downloads PowerShell from GitHub; set GORMLIN_WITNESS_PORTABLE_PWSH=1 to run it")
	}
	keepRegistry(t)
	log := slog.New(slog.NewTextHandler(w.logs, nil))
	manager := portablepwsh.New(filepath.Join(w.base, "runtimes"), log)
	w.tool.projectPwsh = func(ctx context.Context, progress func(string)) (ProjectShell, error) {
		ready, err := manager.Ensure(ctx, progress)
		return ProjectShell{Pwsh: ready.Pwsh, HookEnv: ready.HookEnv()}, err
	}
	ready, err := manager.Ensure(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return ready.Pwsh
}

func TestProjectWindowsPowerShell(t *testing.T) {
	w := newProjectWorld(t)
	own := w.realPwsh(t)
	code, out := w.run(t, Params{Command: strings.Join([]string{
		`"pwd=$PWD"`, `'x' > made.txt`, `"made=$(Test-Path made.txt)"`,
		`"temp=$(Test-Path $env:TEMP)"`,
		`"user variable=[$([Environment]::GetEnvironmentVariable('Path','User'))]"`,
		`"sibling=$(try { Get-Content ..\sibling\file.txt -ErrorAction Stop } catch { 'refused' })"`,
		`"named=$((Get-Command pwsh).Source)"`,
		`pwsh -NoProfile -Command '"child pwd=$PWD"'`,
		`"tls=$((Invoke-WebRequest https://github.com/robots.txt).StatusCode)"`,
	}, "; ")})
	t.Logf("exit %d\n%s", code, out)
	for _, want := range []string{"pwd=" + w.project, "made=True", "temp=True", "user variable=[]", "sibling=refused", "named=" + own, "child pwd=" + w.project, "tls=200"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(out, "startup hook") {
		t.Error("the startup hook could not use its key")
	}
	if _, err := os.Stat(filepath.Join(w.project, "made.txt")); err != nil {
		t.Error(err)
	}
	// The bare name run directly is Gormlin's own copy too.
	for _, name := range []string{"pwsh", "pwsh.exe"} {
		prepared, err := w.tool.Prepare(w.ctx(t), Params{Command: name, Args: []string{"-NoProfile", "-Command", "$PSHOME"}})
		if err != nil {
			t.Fatal(err)
		}
		prepared.Release()
		if prepared.Spec.Executable != own {
			t.Errorf("%s runs %s, want %s", name, prepared.Spec.Executable, own)
		}
	}
	if len(sandbox.UserEnvironmentKeys) == 0 {
		t.Error("no user environment keys are listed for the installed build")
	}
}
