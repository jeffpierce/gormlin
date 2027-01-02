package container

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestMain lets the test binary stand in for the docker and podman CLIs: a
// copy named docker or podman is placed first on PATH, so production
// discovery (PATH lookup, runTool) runs unchanged. FAKE_<NAME>_VERSION picks
// the `version` outcome; FAKE_<NAME>_INSPECT=fail makes `image inspect` fail.
func TestMain(m *testing.M) {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
	if base == "docker" || base == "podman" {
		os.Exit(fakeCLI(strings.ToUpper(base), os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeCLI(name string, args []string) int {
	if len(args) >= 2 && args[0] == "image" && args[1] == "inspect" {
		if os.Getenv("FAKE_"+name+"_INSPECT") == "fail" {
			fmt.Fprintln(os.Stderr, "Cannot connect to the engine socket")
			return 1
		}
		return 0
	}
	if len(args) >= 1 && args[0] == "version" {
		out := os.Getenv("FAKE_" + name + "_VERSION")
		if out == "down" {
			fmt.Println(`{"Client":{"Version":"27.0.0"}}`)
			fmt.Fprintln(os.Stderr, "failed to connect to the docker API")
			return 1
		}
		fmt.Print(out)
		return 0
	}
	return 0
}

// installFake puts a fake CLI named name in a fresh directory at the front
// of PATH.
func installFake(t *testing.T, name, versionOut string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := name
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, file), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_"+strings.ToUpper(name)+"_VERSION", versionOut)
}

func quietManager() *Manager { return NewManager(slog.New(slog.NewTextHandler(io.Discard, nil))) }

const dockerReady = `{"Client":{"Version":"27.0.0"},"Server":{"Version":"27.1.1"}}`

func TestRefreshDockerReadyNeedsServerVersion(t *testing.T) {
	installFake(t, "docker", dockerReady)
	det := quietManager().Refresh(context.Background())
	if !det.Available || det.Runtime != "docker" || det.Version != "27.1.1" || det.Path == "" {
		t.Fatalf("detection = %+v", det)
	}
}

func TestRefreshDockerClientOnlyIsUnavailableWithPath(t *testing.T) {
	installFake(t, "docker", `{"Client":{"Version":"27.0.0"}}`)
	det := quietManager().Refresh(context.Background())
	if det.Available || det.Runtime != "docker" || det.Path == "" || !strings.Contains(det.Cause, "Server.Version") {
		t.Fatalf("detection = %+v", det)
	}
}

// A docker CLI whose engine is down must not hand the launch to podman.
func TestRefreshDockerOutageDoesNotFallThroughToPodman(t *testing.T) {
	installFake(t, "podman", `{"Client":{"Version":"5.0.0"}}`)
	installFake(t, "docker", "down")
	det := quietManager().Refresh(context.Background())
	if det.Available || det.Runtime != "docker" || det.Path == "" || !strings.Contains(det.Cause, "failed to connect") {
		t.Fatalf("detection = %+v", det)
	}
}

func TestRefreshMalformedOutputFailsClosed(t *testing.T) {
	installFake(t, "docker", "not json")
	det := quietManager().Refresh(context.Background())
	if det.Available || !strings.Contains(det.Cause, "invalid JSON") {
		t.Fatalf("detection = %+v", det)
	}
}

func TestRefreshCancelledContextProbesNothing(t *testing.T) {
	installFake(t, "docker", dockerReady)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	det := quietManager().Refresh(ctx)
	if det.Available || !strings.Contains(det.Cause, "context canceled") {
		t.Fatalf("detection = %+v", det)
	}
}

func TestParseVersionPodmanAcceptsLocalClient(t *testing.T) {
	got, err := parseVersion("podman", []byte(`{"Client":{"Version":"5.2.0"}}`))
	if err != nil || got != "5.2.0" {
		t.Fatalf("podman client-only = %q, %v", got, err)
	}
	got, err = parseVersion("podman", []byte(`{"Client":{"Version":"5.2.0"},"Server":{"Version":"5.2.1"}}`))
	if err != nil || got != "5.2.1" {
		t.Fatalf("podman with server = %q, %v", got, err)
	}
	if _, err := parseVersion("podman", []byte(`{}`)); err == nil {
		t.Fatal("podman without any version accepted")
	}
}

func launchRequest(t *testing.T) Request {
	t.Helper()
	ws := t.TempDir()
	return Request{
		Sandbox:   seam.AgentSandbox{Agent: "a", Mode: seam.SandboxContainer, Image: "local/img:1"},
		Workspace: ws, Argv: []string{"true"},
	}
}

func TestWrapProbesFreshAndRunsWithoutPull(t *testing.T) {
	installFake(t, "docker", dockerReady)
	m := quietManager()
	launch, err := m.Wrap(context.Background(), launchRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	defer launch.Release()
	if !slices.Contains(launch.Spec.Args, "--pull=never") {
		t.Fatalf("args lack --pull=never: %v", launch.Spec.Args)
	}
	// The engine goes down after the last probe: the next launch must notice.
	t.Setenv("FAKE_DOCKER_VERSION", "down")
	if _, err := m.Wrap(context.Background(), launchRequest(t)); err == nil || !strings.Contains(err.Error(), "no container runtime") {
		t.Fatalf("Wrap with engine down = %v", err)
	}
}

func TestWrapImageInspectFailurePreservesEngineError(t *testing.T) {
	installFake(t, "docker", dockerReady)
	t.Setenv("FAKE_DOCKER_INSPECT", "fail")
	_, err := quietManager().Wrap(context.Background(), launchRequest(t))
	if err == nil || !strings.Contains(err.Error(), "Cannot connect to the engine socket") ||
		strings.Contains(err.Error(), "is not available locally") {
		t.Fatalf("Wrap error = %v", err)
	}
}
