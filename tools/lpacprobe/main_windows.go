// lpacprobe exercises Windows Project exec through Prepare and jobprocess,
// without starting Gormlin. Run with outside, credential, build, or unavailable.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
	"github.com/jeffpierce/gormlin/internal/workspace"
	"golang.org/x/sys/windows"
)

func main() {
	if len(os.Args) == 4 && os.Args[1] == "check-read" {
		_, err := os.ReadFile(os.Args[2])
		if !errors.Is(err, os.ErrPermission) {
			fmt.Fprintf(os.Stderr, "expected read permission denial, got %v\n", err)
			os.Exit(1)
		}
		if data, err := os.ReadFile(os.Args[3]); err != nil || string(data) != "fixture" {
			fmt.Fprintf(os.Stderr, "expected allowed fixture read, got %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile("created.txt", []byte("created"), 0600); err != nil {
			fmt.Fprintf(os.Stderr, "expected writable Project root: %v\n", err)
			os.Exit(1)
		}
		if data, err := os.ReadFile("created.txt"); err != nil || string(data) != "created" {
			fmt.Fprintf(os.Stderr, "expected to read back a newly created Project file: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("read denied; allowed control readable")
		fmt.Fprintln(os.Stderr, "stderr captured")
		return
	}
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: lpacprobe outside|credential|build|unavailable")
		os.Exit(2)
	}
	if err := probe(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func probe(which string) error {
	base, err := os.MkdirTemp(os.Getenv("LOCALAPPDATA"), "gormlin-lpac-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(base)
	root := filepath.Join(base, "project")
	added := filepath.Join(base, "added")
	for _, dir := range []string{root, added} {
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
	}
	cache := filepath.Join(base, "cache")
	credentials := filepath.Join(root, "enrolled.json")
	outside := filepath.Join(base, "outside.txt")
	allowed := filepath.Join(added, "allowed.txt")
	for _, path := range []string{credentials, outside, allowed} {
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			return err
		}
	}
	execution := tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}
	if which != "unavailable" {
		execution.ReadProjectBoundary = func(_ context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
			rules := []seam.PermissionRule{{Subject: "fs", Scope: "path:" + added, Agent: "*", Level: seam.PermissionAlwaysAllow}}
			return credentialpaths.ProjectBoundary(root, rules, agent, credentialpaths.Sources{
				EnrolledFiles: func() ([]string, error) { return []string{credentials}, nil },
			})
		}
	}
	ctx, cancel := context.WithTimeout(workspace.Override(context.Background(), root), time.Minute)
	defer cancel()
	ctx = tools.WithExecutionContext(ctx, execution)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	tool := toolsexec.NewWithRuntimeResolver(nil, nil, &sandbox.Confiner{CacheRoot: cache, Log: log})
	var params toolsexec.Params
	switch which {
	case "outside", "credential":
		file := outside
		if which == "credential" {
			file = credentials
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		body, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		exe = filepath.Join(root, "probe.exe")
		if err := os.WriteFile(exe, body, 0700); err != nil {
			return err
		}
		params = toolsexec.Params{Command: exe, Args: []string{"check-read", file, allowed}}
	case "build":
		files := map[string]string{"go.mod": "module example.test/lpacprobe\n\ngo 1.22\n",
			"main.go": "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"built\") }\n"}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
				return err
			}
		}
		params = toolsexec.Params{Command: "go", Args: []string{"build", "-o", "fixture.exe", "."}}
	case "unavailable":
		params = toolsexec.Params{Command: "cmd.exe", Args: []string{"/d", "/c", "echo unexpected"}}
	default:
		return fmt.Errorf("unknown witness %q", which)
	}
	prepared, err := tool.Prepare(ctx, params)
	if which == "unavailable" {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeProjectReadBoundaryUnavailable || prepared.Spec.Executable != "" {
			return fmt.Errorf("expected typed refusal, got %v", err)
		}
		fmt.Println(typed.Code)
		return nil
	}
	if err != nil {
		return err
	}
	defer prepared.Release()
	var mu sync.Mutex
	var stdout, stderr strings.Builder
	process, err := jobprocess.NewWithLogger(log).Start(ctx, prepared.Spec, func(source seam.JobOutputSource, bytes []byte) {
		mu.Lock()
		defer mu.Unlock()
		if source == seam.JobStdout {
			stdout.Write(bytes)
		} else {
			stderr.Write(bytes)
		}
	})
	if process != nil {
		defer process.Close()
	}
	if err != nil {
		return err
	}
	exit, err := process.Wait(ctx)
	if err != nil {
		return err
	}
	if !exit.GroupEmpty || !exit.OutputDrainComplete || exit.RootExitCode == nil || *exit.RootExitCode != 0 {
		return fmt.Errorf("probe process exit %+v, stdout %q, stderr %q", exit, stdout.String(), stderr.String())
	}
	if err := process.Close(); err != nil {
		return err
	}
	prepared.Release()
	if which == "build" {
		if _, err := os.Stat(filepath.Join(root, "fixture.exe")); err != nil {
			return err
		}
		fmt.Println("go build produced fixture.exe")
	} else {
		if !strings.Contains(stdout.String(), "read denied; allowed control readable") || !strings.Contains(stderr.String(), "stderr captured") {
			return fmt.Errorf("unexpected output stdout %q, stderr %q", stdout.String(), stderr.String())
		}
		created := filepath.Join(root, "created.txt")
		dacl, err := windows.GetNamedSecurityInfo(created, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		if strings.Contains(dacl.String(), prepared.Spec.WindowsLPAC.PackageSID) {
			return errors.New("cleanup left the retired package SID on a generated file")
		}
		fmt.Print(stdout.String())
		fmt.Println("project write/read succeeded; generated-file grant revoked")
	}
	return nil
}
