package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestProjectBoundaryThroughJobLauncher(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("requires bubblewrap")
	}
	base := t.TempDir()
	project, added := filepath.Join(base, "project"), filepath.Join(base, "added")
	for _, dir := range []string{project, added} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	outside, granted := filepath.Join(base, "outside"), filepath.Join(added, "granted")
	credential, link := filepath.Join(project, "auth.json"), filepath.Join(project, "alias")
	credentialDir := filepath.Join(added, "credentials")
	if err := os.Mkdir(credentialDir, 0700); err != nil {
		t.Fatal(err)
	}
	credentialInAdded := filepath.Join(credentialDir, "auth.json")
	for path, body := range map[string]string{
		outside: "fixture-outside", granted: "fixture-granted", credential: "fixture-credential", credentialInAdded: "fixture-credential",
		filepath.Join(project, "go.mod"):  "module example.test/project\n\ngo 1.23\n",
		filepath.Join(project, "main.go"): "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"built inside project\") }\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	var receipts strings.Builder
	log := slog.New(slog.NewTextHandler(io.MultiWriter(t.Output(), &receipts), nil))
	tool := projectTool(base, log, func(_ context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		return credentialpaths.ProjectBoundary(root, []seam.PermissionRule{
			{Agent: string(agent), Scope: "path:" + added, Subject: "fs.read", Level: seam.PermissionAlwaysAllow},
		}, agent, credentialpaths.Sources{EnrolledFiles: func() ([]string, error) { return []string{credential, credentialDir}, nil }})
	})
	ctx := projectTestContext(t, project)
	launcher := jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	run := func(command string, args ...string) (int64, string) {
		t.Helper()
		prepared, err := tool.Prepare(ctx, Params{Command: command, Args: args})
		if err != nil {
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.UnderlyingCause.Type == "mechanism_unavailable" && os.Getenv("GORMLIN_REQUIRE_PROJECT_SANDBOX") == "" {
				t.Skipf("sandbox unavailable: %v", err)
			}
			t.Fatal(err)
		}
		defer prepared.Release()
		var mu sync.Mutex
		var output strings.Builder
		receipts.Reset()
		process, err := launcher.Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, data []byte) {
			mu.Lock()
			defer mu.Unlock()
			output.Write(data)
		})
		if process != nil {
			defer process.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		exit, err := process.Wait(ctx)
		if err != nil || exit.RootExitCode == nil || !exit.OutputDrainComplete {
			t.Fatalf("wait: %+v, %v", exit, err)
		}
		logged := receipts.String()
		if strings.Count(logged, "sandbox Project command launched") != 1 || !strings.Contains(logged, "read_roots=") || !strings.Contains(logged, "cloud_credentials") || !strings.Contains(logged, "mechanism=bwrap") {
			t.Fatalf("expected one Project launch receipt: %s", logged)
		}
		return *exit.RootExitCode, strings.TrimSpace(output.String())
	}
	for path, want := range map[string]string{outside: "No such file", link: "No such file", credential: "Permission denied", credentialInAdded: "Permission denied"} {
		code, output := run("/usr/bin/cat", path)
		t.Logf("read %s: exit=%d output=%s", filepath.Base(path), code, output)
		if code != 1 || !strings.Contains(output, want) {
			t.Fatalf("read %s was not denied: exit=%d output=%s", filepath.Base(path), code, output)
		}
	}
	code, output := run("/usr/bin/cat", granted)
	t.Logf("read added folder: exit=%d output=%s", code, output)
	if code != 0 || output != "fixture-granted" {
		t.Fatalf("added folder read: exit=%d output=%s", code, output)
	}
	if code, output := run("/bin/sh", "-c", `echo denied > "$1"`, "sh", granted); code == 0 {
		t.Fatalf("added folder accepted a write: %s", output)
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal(err)
	}
	code, output = run("go", "build", "-o", "fixture", ".")
	t.Logf("go build: exit=%d output=%s", code, output)
	if code != 0 {
		t.Fatalf("go build: %s", output)
	}
	// An abstract socket of the host, such as a desktop bus, is out of reach.
	socket := fmt.Sprintf("gormlin-test-%d", time.Now().UnixNano())
	listener, err := net.Listen("unix", "@"+socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	code, output = run("/usr/bin/python3", "-c", "import socket\ns=socket.socket(socket.AF_UNIX)\ntry:\n s.connect('\\0"+socket+"')\n print('CONNECTED')\nexcept OSError as e:\n print('refused', e)")
	t.Logf("host abstract socket: exit=%d output=%s", code, output)
	if strings.Contains(output, "CONNECTED") {
		t.Fatal("a Project command reached a host abstract socket")
	}
	if !strings.Contains(receipts.String(), "host_socket_guard=") || !strings.Contains(receipts.String(), "operation_id=op-1") {
		t.Fatalf("launch receipt lacks the socket guard or the operation: %s", receipts.String())
	}
	if _, err := exec.LookPath("git"); err == nil {
		if code, output := run("/bin/sh", "-c", "git init -q . && git add main.go && git -c user.name=T -c user.email=t@t commit -qm one && git log --oneline"); code != 0 || !strings.Contains(output, "one") {
			t.Fatalf("git: exit=%d output=%s", code, output)
		}
	}
	if code, output := run("./fixture", "unused"); code != 0 || output != "built inside project" {
		t.Fatalf("built Project executable: exit=%d output=%s", code, output)
	}
}

func TestProjectBoundaryRefusesMissingMechanism(t *testing.T) {
	project := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	tool := projectTool(t.TempDir(), nil, func(_ context.Context, root string, _ seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		return &seam.ProjectReadBoundary{Root: root}, nil
	})
	_, err := tool.Prepare(projectTestContext(t, project), Params{Command: "/bin/true", Args: []string{"unused"}})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != codeProjectSandboxRefused || typed.UnderlyingCause.Type != "mechanism_unavailable" {
		t.Fatalf("missing bwrap: %v", err)
	}
	t.Log(err)
	path := filepath.Join(os.Getenv("PATH"), "bwrap")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = tool.Prepare(projectTestContext(t, project), Params{Command: "/bin/true", Args: []string{"unused"}})
	if !errors.As(err, &typed) || typed.Code != codeProjectSandboxRefused || typed.UnderlyingCause.Type != "mechanism_unavailable" {
		t.Fatalf("untrusted bubblewrap: %v", err)
	}
}

func TestProjectBoundaryRefusesRedirectedCache(t *testing.T) {
	base, project, outside := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "cache")); err != nil {
		t.Fatal(err)
	}
	tool := projectTool(base, nil, func(_ context.Context, root string, _ seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		return &seam.ProjectReadBoundary{Root: root}, nil
	})
	_, err := tool.Prepare(projectTestContext(t, project), Params{Command: "/bin/true", Args: []string{"unused"}})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != codeProjectSandboxRefused || typed.UnderlyingCause.Type != "policy_setup_failed" {
		t.Fatalf("redirected tool cache: %v", err)
	}
}

func projectTool(base string, log *slog.Logger, read func(context.Context, string, seam.OpaqueID) (*seam.ProjectReadBoundary, error)) *Tool {
	tool := New(Table{}, nil)
	tool.confiner = &sandbox.Confiner{
		Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, CacheRoot: filepath.Join(base, "cache"), Log: log,
		ReadProjectBoundary: read,
	}
	return tool
}

func projectTestContext(t *testing.T, root string) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	return tools.WithExecutionContext(ctx, tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		WorkspaceRoot:  root, StandingAgentID: "agent:test", OperationID: "op-1", ToolCallID: "call-1",
	})
}
