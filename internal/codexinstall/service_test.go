package codexinstall

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCodexInstallControlledHelper(t *testing.T) {
	if os.Getenv("GORMLIN_CODEX_INSTALL_HELPER") != "1" {
		return
	}
	home, bin, target := os.Getenv("GORMLIN_CODEX_HOME"), os.Getenv("GORMLIN_CODEX_BIN"), codexName()
	if os.Getenv("CODEX_HOME") != "" || os.Getenv("OPENAI_API_KEY") != "" ||
		os.Getenv("CODEX_NON_INTERACTIVE") != "1" || os.Getenv("HOME") != home ||
		!hasPath(os.Getenv("PATH"), os.Getenv("GORMLIN_CODEX_PATH")) {
		os.Exit(91)
	}
	if os.Getenv("GORMLIN_CODEX_INSTALL_MODE") == "wait" {
		time.Sleep(time.Minute)
	}
	mode := os.FileMode(0o755)
	if runtime.GOOS == "windows" {
		mode = 0o600
	}
	if err := os.WriteFile(filepath.Join(bin, target), []byte("controlled local executable"), mode); err != nil {
		os.Exit(92)
	}
	os.Exit(0)
}

func TestServiceObservesControlledInstallAndExecutableDiscovery(t *testing.T) {
	home := t.TempDir()
	searchPath := filepath.Join(t.TempDir(), "path")
	bin := filepath.Join(home, ".local", "bin")
	if runtime.GOOS == "windows" {
		bin = filepath.Join(home, "LocalAppData", "Programs", "OpenAI", "Codex", "bin")
	}
	if err := os.MkdirAll(searchPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(searchPath, "powershell.exe"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", searchPath)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "LocalAppData"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "must-not-be-inherited"))
	t.Setenv("OPENAI_API_KEY", "must-not-be-inherited")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := New(Options{Launcher: jobprocess.NewWithLogger(log),
		Discovery: providerhost.NewCredentialDiscovery(nil, nil, log), Logger: log})
	service.plan = func(seam.OpaqueID) (seam.JobProcessSpec, string, error) {
		_, env, envErr := installerEnvironment()
		if envErr != nil {
			return seam.JobProcessSpec{}, "", envErr
		}
		env = append(env, "GORMLIN_CODEX_INSTALL_HELPER=1", "GORMLIN_CODEX_HOME="+home,
			"GORMLIN_CODEX_BIN="+bin, "GORMLIN_CODEX_PATH="+searchPath)
		return seam.JobProcessSpec{Executable: executable,
			Args: []string{"-test.run=^TestCodexInstallControlledHelper$"}, Env: env, Workdir: home}, "", nil
	}
	defer service.Close()

	initial, err := service.Install(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if initial.CommandID == "" {
		t.Fatal("host did not mint an operation identity")
	}
	deadline := time.Now().Add(10 * time.Second)
	for !terminal(initial.State) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		initial, err = service.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
	if initial.State != seam.CodexInstallDone || initial.ExitCode == nil || *initial.ExitCode != 0 {
		t.Fatalf("controlled process did not settle successfully: state=%s exit=%v cause=%s process=%s",
			initial.State, initial.ExitCode, initial.CauseType, initial.ProcessError)
	}
	expectedPath, err := filepath.EvalSymlinks(filepath.Join(bin, codexName()))
	if err != nil {
		t.Fatal(err)
	}
	if initial.CodexFound == nil {
		t.Fatalf("fresh discovery reported no found flag: path=%q expected=%q", initial.CodexPath, expectedPath)
	}
	if !*initial.CodexFound {
		t.Fatalf("fresh discovery did not find the controlled executable: path=%q expected=%q",
			initial.CodexPath, expectedPath)
	}
	if !sameExecutablePath(initial.CodexPath, expectedPath) {
		t.Fatalf("fresh discovery named a different executable: path=%q expected=%q",
			initial.CodexPath, expectedPath)
	}
}

func TestServiceRepeatedInstallSharesOperationAndCancelSettles(t *testing.T) {
	home, searchPath := t.TempDir(), filepath.Join(t.TempDir(), "path")
	bin := filepath.Join(home, ".local", "bin")
	if runtime.GOOS == "windows" {
		bin = filepath.Join(home, "LocalAppData", "Programs", "OpenAI", "Codex", "bin")
	}
	if err := os.MkdirAll(searchPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(searchPath, "powershell.exe"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", searchPath)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "LocalAppData"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "must-not-be-inherited"))
	t.Setenv("OPENAI_API_KEY", "must-not-be-inherited")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := New(Options{Launcher: jobprocess.NewWithLogger(log),
		Discovery: providerhost.NewCredentialDiscovery(nil, nil, log), Logger: log})
	service.plan = func(seam.OpaqueID) (seam.JobProcessSpec, string, error) {
		_, env, err := installerEnvironment()
		if err != nil {
			return seam.JobProcessSpec{}, "", err
		}
		env = append(env, "GORMLIN_CODEX_INSTALL_HELPER=1", "GORMLIN_CODEX_INSTALL_MODE=wait",
			"GORMLIN_CODEX_HOME="+home, "GORMLIN_CODEX_BIN="+bin, "GORMLIN_CODEX_PATH="+searchPath)
		return seam.JobProcessSpec{Executable: mustExecutable(t),
			Args: []string{"-test.run=^TestCodexInstallControlledHelper$"}, Env: env, Workdir: home}, "", nil
	}
	defer service.Close()
	first, err := service.Install(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Install(context.Background())
	if err != nil || second.CommandID != first.CommandID {
		t.Fatalf("active install did not return its current operation: first=%s second=%s err=%v",
			first.CommandID, second.CommandID, err)
	}
	cancelled, err := service.Cancel(context.Background(), first.CommandID)
	if err != nil || cancelled.State != seam.CodexInstallCancelling {
		t.Fatalf("exact-operation cancel was not observed: state=%s err=%v", cancelled.State, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !terminal(cancelled.State) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		cancelled, err = service.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
	if cancelled.State != seam.CodexInstallCancelled || cancelled.CommandID != first.CommandID {
		t.Fatalf("cancelled process did not settle under its operation identity: state=%s id=%s",
			cancelled.State, cancelled.CommandID)
	}
}

type contextBlockedDiscovery struct {
	started chan struct{}
	once    sync.Once
}

func (d *contextBlockedDiscovery) Discover(ctx context.Context, _ seam.CredentialDiscoveryRequest) (seam.CredentialDiscoverySnapshot, error) {
	d.once.Do(func() { close(d.started) })
	<-ctx.Done()
	return seam.CredentialDiscoverySnapshot{}, ctx.Err()
}

func TestCancelAndCloseReachBlockedDiscoveryBeforeProcessStart(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, closeService := range []bool{false, true} {
		discovery := &contextBlockedDiscovery{started: make(chan struct{})}
		service := New(Options{Discovery: discovery, Logger: log})
		initial, err := service.Install(context.Background())
		if err != nil || initial.CommandID == "" || initial.State != seam.CodexInstallStarting {
			t.Fatalf("install did not return an immediate host operation: state=%s id=%s err=%v",
				initial.State, initial.CommandID, err)
		}
		select {
		case <-discovery.started:
		case <-time.After(2 * time.Second):
			t.Fatal("service did not begin its owned discovery")
		}
		if closeService {
			if err := service.Close(); err != nil {
				t.Fatal(err)
			}
			settled, err := service.Read(context.Background())
			if err != nil || settled.State != seam.CodexInstallCancelled || settled.CauseType != seam.CodexInstallCauseShutdown {
				t.Fatalf("Close did not settle the discovery operation: state=%s cause=%s err=%v",
					settled.State, settled.CauseType, err)
			}
			continue
		}
		if _, err := service.Cancel(context.Background(), initial.CommandID); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			settled, readErr := service.Read(context.Background())
			if readErr != nil {
				t.Fatal(readErr)
			}
			if terminal(settled.State) {
				if settled.State != seam.CodexInstallCancelled || settled.CommandID != initial.CommandID {
					t.Fatalf("cancel settled the wrong operation: state=%s id=%s", settled.State, settled.CommandID)
				}
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		settled, err := service.Read(context.Background())
		if err != nil || settled.State != seam.CodexInstallCancelled {
			t.Fatalf("cancel did not settle blocked discovery: state=%s err=%v", settled.State, err)
		}
		_ = service.Close()
	}
}

func codexName() string {
	if runtime.GOOS == "windows" {
		return "codex.exe"
	}
	return "codex"
}

func hasPath(path, expected string) bool {
	for _, entry := range filepath.SplitList(path) {
		if filepath.Clean(entry) == filepath.Clean(expected) {
			return true
		}
	}
	return false
}

func mustExecutable(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}
