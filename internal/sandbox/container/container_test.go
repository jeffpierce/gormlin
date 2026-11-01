package container

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestMain turns this test binary into a fake docker when FAKE_RUNTIME is set,
// so no container runtime is needed.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_RUNTIME"); mode != "" {
		os.Exit(fakeRuntime(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeRuntime(mode string, args []string) int {
	switch args[0] {
	case "version":
		if mode == "down" {
			os.Stderr.WriteString("Cannot connect to the Docker daemon\nsecond line\n")
			return 1
		}
		os.Stdout.WriteString(`{"Client":{"Version":"27.0.1"},"Server":{"Version":"27.0.3"}}`)
	case "image":
		if args[2] == "missing:latest" {
			os.Stderr.WriteString("Error: No such image: missing:latest\n")
			return 1
		}
	case "run":
		os.Stdout.WriteString(strings.Join(args, " "))
	case "kill":
		_ = os.WriteFile(os.Getenv("FAKE_KILL_LOG"), []byte(args[1]), 0o600)
	}
	return 0
}

func fakeManager(t *testing.T, mode string) *Manager {
	t.Helper()
	t.Setenv("FAKE_RUNTIME", mode)
	t.Setenv("FAKE_KILL_LOG", filepath.Join(t.TempDir(), "kill.txt"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, exe)
	m.Refresh(context.Background())
	return m
}

func TestDetectAvailableAndUnavailable(t *testing.T) {
	m := fakeManager(t, "up")
	if d := m.Current(); !d.Available || d.Version != "27.0.3" {
		t.Fatalf("want available 27.0.3, got %+v", d)
	}
	m = fakeManager(t, "down")
	d := m.Current()
	if d.Available || !strings.Contains(d.Cause, "Cannot connect to the Docker daemon") || strings.Contains(d.Cause, "second line") {
		t.Fatalf("want unavailable with first stderr line, got %+v", d)
	}
	if _, err := m.Wrap(context.Background(), Request{Sandbox: containerSandbox(), Workspace: t.TempDir(), Argv: []string{"true"}}); err == nil ||
		!strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("want refusal carrying the cause, got %v", err)
	}
}

func containerSandbox() seam.AgentSandbox {
	return seam.AgentSandbox{Agent: "a1", Mode: seam.SandboxContainer, Image: "alpine:3"}
}

func TestWrapBuildsRunAndKillsByName(t *testing.T) {
	m := fakeManager(t, "up")
	ws := t.TempDir()
	sub := filepath.Join(ws, "pkg")
	launch, err := m.Wrap(context.Background(), Request{
		Sandbox: containerSandbox(), Egress: seam.EgressDenyPrivate, Workspace: ws, Workdir: sub,
		Argv: []string{"sh", "-c", "echo hi"}, HostEnv: os.Environ(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Run the produced spec the way a launcher would and read the fake's echo.
	cmd := exec.Command(launch.Spec.Executable, launch.Spec.Args...)
	cmd.Env = launch.Spec.Env
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{"run --rm --name " + launch.Name, "--network none", "-v " + ws + ":/workspace",
		"-w /workspace/pkg", " alpine:3 sh -c echo hi"} {
		if !strings.Contains(got, want) {
			t.Errorf("run line missing %q: %s", want, got)
		}
	}
	if err := launch.Kill(context.Background()); err != nil {
		t.Fatal(err)
	}
	killed, _ := os.ReadFile(os.Getenv("FAKE_KILL_LOG"))
	if string(killed) != launch.Name {
		t.Fatalf("killed %q, want %q", killed, launch.Name)
	}
}

func TestWrapRefusesMissingImageAndOutsideWorkdir(t *testing.T) {
	m := fakeManager(t, "up")
	ws := t.TempDir()
	missing := containerSandbox()
	missing.Image = "missing:latest"
	if _, err := m.Wrap(context.Background(), Request{Sandbox: missing, Workspace: ws, Argv: []string{"true"}}); err == nil ||
		!strings.Contains(err.Error(), "pull it first") || !strings.Contains(err.Error(), "No such image") {
		t.Fatalf("want missing-image refusal with cause, got %v", err)
	}
	if _, err := m.Wrap(context.Background(), Request{Sandbox: containerSandbox(), Workspace: ws,
		Workdir: filepath.Dir(ws), Argv: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Fatalf("want outside-workspace refusal, got %v", err)
	}
}

type fakeProcess struct {
	seam.JobProcess
	terminated bool
}

func (p *fakeProcess) Terminate(context.Context) error { p.terminated = true; return nil }
func (p *fakeProcess) Wait(context.Context) (seam.JobProcessExit, error) {
	return seam.JobProcessExit{}, nil
}
func (p *fakeProcess) Close() error { return nil }

type fakeLauncher struct{ process *fakeProcess }

func (l *fakeLauncher) Start(context.Context, seam.JobProcessSpec, seam.JobOutputSink) (seam.JobProcess, error) {
	l.process = &fakeProcess{}
	return l.process, nil
}

func TestLauncherKillsContainerOnTerminate(t *testing.T) {
	m := fakeManager(t, "up")
	launch, err := m.Wrap(context.Background(), Request{Sandbox: containerSandbox(), Workspace: t.TempDir(), Argv: []string{"sleep", "99"}})
	if err != nil {
		t.Fatal(err)
	}
	inner := &fakeLauncher{}
	l := &Launcher{Inner: inner, Manager: m}
	process, err := l.Start(context.Background(), launch.Spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	killed, _ := os.ReadFile(os.Getenv("FAKE_KILL_LOG"))
	if string(killed) != launch.Name || !inner.process.terminated {
		t.Fatalf("container kill %q (want %q), inner terminated %v", killed, launch.Name, inner.process.terminated)
	}
}
