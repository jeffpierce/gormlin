//go:build windows

package exec

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runtime=wsl and a direct wsl.exe command both run as the job root through
// Prepare and the job launcher, the path the exec tool takes, and return the
// command's output (gormlin, 2026-12-01: both failed with "The specified
// process is not part of a job." while Gormlin carried the Store pwsh's
// package identity and no PowerShell Desktop AppX container existed).
func TestWSLRuntimeAndDirectRootReturnOutput(t *testing.T) {
	if _, err := os.Stat(filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")); err != nil {
		t.Skip("wsl.exe not installed")
	}
	w := newWinWorld(t)
	for _, tc := range []struct {
		name, want string
		params     Params
	}{
		{"runtime=wsl", "wsl-runtime-ok", Params{Command: "echo wsl-runtime-ok", Runtime: "wsl", Workdir: w.ws}},
		{"direct wsl.exe", "wsl-direct-ok", Params{Command: filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe"), Args: []string{"-e", "echo", "wsl-direct-ok"}, Workdir: w.ws}},
	} {
		out, code := w.launchParams(t, tc.params)
		if code != 0 || strings.TrimSpace(out) != tc.want {
			t.Fatalf("%s: exit %d output %q, want %q\n%s", tc.name, code, out, tc.want, w.logs.String())
		}
	}
	if !strings.Contains(w.logs.String(), "root_packaged=false") {
		t.Fatalf("a wsl root was created with a package identity:\n%s", w.logs.String())
	}
}

// launchParams is launch for full Params (a runtime as well as a command).
func (w winWorld) launchParams(t *testing.T, params Params) (string, int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx = agentCtx(ctx, w.ws, seam.PermissionTierFull)
	prepared, err := w.tool.Prepare(ctx, params)
	if err != nil {
		t.Fatalf("prepare %+v: %v", params, err)
	}
	defer prepared.Release()
	out := &lockedBuffer{}
	proc, err := jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(w.logs, nil))).Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, b []byte) { out.Write(b) })
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer proc.Close()
	exit, err := proc.Wait(ctx)
	if err != nil || exit.RootExitCode == nil {
		t.Fatalf("wait: exit=%+v err=%v", exit, err)
	}
	t.Logf("[%s] %s -> exit %d: %q", params.Runtime, params.Command, *exit.RootExitCode, out.String())
	return out.String(), *exit.RootExitCode
}
