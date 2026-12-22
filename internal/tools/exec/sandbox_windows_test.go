//go:build windows

package exec

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// legacyWindowsWriteLimited exercises the Low-integrity path with no tier stamp. Explicit Project access requires a read allowlist.
const legacyWindowsWriteLimited seam.PermissionTier = ""

// agentCtx is an agent call at tier whose workspace is ws.
func agentCtx(parent context.Context, ws string, tier seam.PermissionTier) context.Context {
	ctx := workspace.Override(parent, ws)
	return tools.WithExecutionContext(ctx, tools.ExecutionContext{StandingAgentID: "agent:wintest", PermissionTier: seam.ResolvedPermissionTier{Tier: tier}})
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// winWorld is a fake data root holding a secret, a workspace, a folder outside
// every write root and a tool cache, all under the test's temp folder.
type winWorld struct {
	tool                             *Tool
	logs                             *lockedBuffer
	data, secret, ws, outside, cache string
}

func newWinWorld(t *testing.T) winWorld {
	t.Helper()
	for _, name := range []string{"git", "go", "node", "pwsh"} {
		if _, err := osexec.LookPath(name); err != nil {
			t.Skipf("%s is not installed: %v", name, err)
		}
	}
	base := t.TempDir()
	w := winWorld{logs: &lockedBuffer{}, data: filepath.Join(base, "data"), ws: filepath.Join(base, "ws"),
		outside: filepath.Join(base, "outside"), cache: filepath.Join(base, "cache")}
	w.secret = filepath.Join(w.data, "secret.txt")
	for _, dir := range []string{w.data, w.ws, w.outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(w.secret, []byte("data-root-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(w.logs, nil))
	// The real runtime table: a bare command runs through pwsh, the default.
	table, err := ResolveAll(Config{}, log)
	if err != nil {
		t.Fatal(err)
	}
	w.tool = New(table, nil)
	w.tool.confiner = &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} },
		DataRoot: w.data, CacheRoot: w.cache, Log: log}
	return w
}

// launch runs one command through Prepare and the job launcher, the path exec
// and background jobs take, and returns its output and exit code.
func (w winWorld) launch(t *testing.T, tier seam.PermissionTier, name string, args ...string) (string, int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	ctx = agentCtx(ctx, w.ws, tier)
	prepared, err := w.tool.Prepare(ctx, Params{Command: name, Args: args, Workdir: w.ws})
	if err != nil {
		t.Fatalf("prepare %s: %v", name, err)
	}
	defer prepared.Release()
	want := seam.ConfineLowIntegrity
	if tier == seam.PermissionTierFull {
		want = "" // full access is unconfined
	}
	if prepared.Spec.Confinement != want {
		t.Fatalf("%s at %s declared confinement %q, want %q", name, tier, prepared.Spec.Confinement, want)
	}
	out := &lockedBuffer{}
	proc, err := jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(w.logs, nil))).Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, b []byte) { out.Write(b) })
	if err != nil {
		t.Fatalf("launch %s: %v", name, err)
	}
	defer proc.Close()
	exit, err := proc.Wait(ctx)
	if err != nil || !exit.RootExited || exit.RootExitCode == nil {
		t.Fatalf("wait %s: exit=%+v err=%v", name, exit, err)
	}
	t.Logf("[%s] %s %s -> exit %d: %s", tier, name, strings.Join(args, " "), *exit.RootExitCode, firstLine(out.String()))
	return out.String(), *exit.RootExitCode
}

const (
	nodeWrite = "require('fs').writeFileSync(process.argv[1], 'x')"
	nodeRead  = "process.stdout.write(require('fs').readFileSync(process.argv[1], 'utf8'))"
)

// longSpelling is p as the sandbox names it to children: it resolves every
// write root (sandbox.go cacheFolder), and on Windows filepath.EvalSymlinks
// returns the long spelling of an 8.3 name (a volume may keep both
// C:\Users\RUNNER~1 and C:\Users\runneradmin).
func longSpelling(t *testing.T, p string) string {
	t.Helper()
	long, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("resolve %q: %v", p, err)
	}
	return long
}

// shortSpelling is p spelled with 8.3 names, or p itself when this volume
// keeps no short name for it (fsutil 8dot3name disabled).
func shortSpelling(t *testing.T, p string) string {
	t.Helper()
	buf := make([]uint16, 1024)
	n, err := windows.GetShortPathName(windows.StringToUTF16Ptr(p), &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		t.Fatalf("GetShortPathName(%q): %d, %v", p, n, err)
	}
	return windows.UTF16ToString(buf[:n])
}

// assertGoCacheUnder launches `go env GOCACHE` write-limited and fails unless
// the child's cache sits in cacheRoot, the tool cache as the confiner was
// given it. Both sides are compared in their long spelling: the child reports
// what the sandbox set, and the sandbox resolves the cache root first, so a
// short-spelled TEMP (the CI runner: C:\Users\RUNNER~1\...) names the same
// folder as its long form and must not read as a different one.
func (w winWorld) assertGoCacheUnder(t *testing.T, cacheRoot string) string {
	t.Helper()
	want := longSpelling(t, cacheRoot)
	out, code := w.launch(t, legacyWindowsWriteLimited, "go", "env", "GOCACHE")
	got := strings.TrimSpace(out)
	if code != 0 || !strings.HasPrefix(got, want+string(os.PathSeparator)) {
		t.Fatalf("write-limited go cache is %q (exit %d), want under %q", out, code, want)
	}
	t.Logf("child go cache %q is under %q, given as %q", got, want, cacheRoot)
	return got
}

func TestWindowsSandboxRunsToolsAndHoldsItsBoundaries(t *testing.T) {
	w := newWinWorld(t)
	for _, tier := range []seam.PermissionTier{legacyWindowsWriteLimited, seam.PermissionTierFull} {
		for _, c := range [][]string{{"git", "--version"}, {"go", "version"}, {"node", "--version"},
			{"pwsh", "-NoProfile", "-NonInteractive", "-Command", "Write-Output pwsh-ok"}} {
			if out, code := w.launch(t, tier, c[0], c[1:]...); code != 0 || strings.TrimSpace(out) == "" {
				t.Fatalf("%v at %s: exit %d output %q", c, tier, code, out)
			}
		}
		if out, code := w.launch(t, tier, "git --version; go version; node --version"); code != 0 || strings.Count(out, "\n") < 3 {
			t.Fatalf("bare command through the default runtime at %s: exit %d output %q", tier, code, out)
		}
		made := filepath.Join(w.ws, "made-"+string(tier)+".txt")
		if out, code := w.launch(t, tier, "node", "-e", nodeWrite, made); code != 0 {
			t.Fatalf("workspace write at %s failed: exit %d %s\nreceipts:\n%s", tier, code, firstLine(out), w.logs.String())
		}
		if _, err := os.Stat(made); err != nil {
			t.Fatalf("workspace write at %s is not on disk: %v", tier, err)
		}
		// Full access blocks nothing (project lead, 2026-11-10); the legacy sandbox still hides the data root.
		out, code := w.launch(t, tier, "node", "-e", nodeRead, w.secret)
		read := code == 0 && strings.Contains(out, "data-root-secret")
		if tier == seam.PermissionTierFull && !read {
			t.Fatalf("full access could not read the data root: exit %d %q", code, out)
		}
		if tier != seam.PermissionTierFull && read {
			t.Fatalf("child read the data root at %s: exit %d %q", tier, code, out)
		}
		outside := filepath.Join(w.outside, "made-"+string(tier)+".txt")
		_, code = w.launch(t, tier, "node", "-e", nodeWrite, outside)
		_, statErr := os.Stat(outside)
		if tier == seam.PermissionTierFull && (code != 0 || statErr != nil) {
			t.Fatalf("full tier could not write outside the workspace: exit %d stat %v", code, statErr)
		}
		if tier != seam.PermissionTierFull && (code == 0 || statErr == nil) {
			t.Fatalf("write-limited child wrote outside the workspace: exit %d stat %v", code, statErr)
		}
	}
	w.assertGoCacheUnder(t, w.cache)
	logs := w.logs.String()
	for _, want := range []string{"mechanism=windows_low_integrity", "confinement=low_integrity"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("receipts lack %s:\n%s", want, logs)
		}
	}
	// The first launch at each tier shows the lasting protections it set; the
	// receipts name the roots as the sandbox resolved them, so resolve these.
	escaped := func(path string) string { return strings.ReplaceAll(longSpelling(t, path), `\`, `\\`) }
	data, workspace := escaped(w.data), escaped(w.ws)
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "sandbox child started") && strings.Contains(line, "protections_set=\"[") && strings.Contains(line, data) {
			t.Logf("receipt: %s", line)
		}
	}
	if !strings.Contains(logs, workspace) {
		t.Fatalf("receipts never name the workspace %s as a write root:\n%s", workspace, logs)
	}
}

// The tool cache may reach the confiner in 8.3 form, as the CI runner's
// C:\Users\RUNNER~1\AppData\Local\Temp does; the check then must compare
// resolved spellings, not the letters the operator happened to use.
func TestWindowsSandboxCacheRootShortSpelling(t *testing.T) {
	w := newWinWorld(t)
	if err := os.MkdirAll(w.cache, 0o700); err != nil {
		t.Fatal(err)
	}
	short := shortSpelling(t, w.cache)
	if short == w.cache {
		t.Skipf("this volume keeps no 8.3 name for %q (fsutil 8dot3name query %s); nothing to construct",
			w.cache, filepath.VolumeName(w.cache))
	}
	t.Logf("cache root %q has the 8.3 spelling %q", w.cache, short)
	w.tool.confiner.CacheRoot = short
	w.assertGoCacheUnder(t, short)
}

// The foreground path without a job service (exec.Cmd) carries the token too.
func TestWindowsSandboxRunPathIsConfined(t *testing.T) {
	w := newWinWorld(t)
	ctx := agentCtx(context.Background(), w.ws, legacyWindowsWriteLimited)
	result, err := w.tool.Run(ctx, Params{Command: "node", Args: []string{"-e", nodeWrite, filepath.Join(w.outside, "run.txt")}, Workdir: w.ws})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode == 0 {
		t.Fatalf("exec.Cmd path wrote outside the workspace: %+v", result)
	}
	t.Logf("run path outside write refused: exit %d stderr %q", result.ExitCode, firstLine(result.Stderr))
}

// A write-limited go build compiles into the tool cache, the one shared
// folder such a child may write besides its workspace and temp.
func TestWindowsSandboxGoBuildUsesTheToolCache(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the standard library into an empty cache")
	}
	w := newWinWorld(t)
	files := map[string]string{"go.mod": "module hello\n\ngo 1.26\n", "main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello from the sandbox\") }\n"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(w.ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, code := w.launch(t, legacyWindowsWriteLimited, "go", "build", "-o", "hello.exe", "."); code != 0 {
		t.Fatalf("sandboxed go build failed: exit %d %s", code, out)
	}
	if out, code := w.launch(t, legacyWindowsWriteLimited, filepath.Join(w.ws, "hello.exe")); code != 0 || !strings.Contains(out, "hello from the sandbox") {
		t.Fatalf("built program: exit %d %q", code, out)
	}
	if entries, err := os.ReadDir(filepath.Join(w.cache, "go-build")); err != nil || len(entries) == 0 {
		t.Fatalf("the go build cache was not written: %v", err)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
