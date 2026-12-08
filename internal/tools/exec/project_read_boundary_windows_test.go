//go:build windows

package exec

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestWindowsProjectExecRefusesWithoutReadBoundary(t *testing.T) {
	logs := &lockedBuffer{}
	tool := New(Table{}, nil)
	tool.confiner = &sandbox.Confiner{
		Log: slog.New(slog.NewTextHandler(logs, nil)),
		Security: func() seam.SecurityConfig {
			t.Fatal("Project command reached the legacy OS sandbox")
			return seam.SecurityConfig{}
		},
	}
	root := t.TempDir()
	ctx := agentCtx(context.Background(), root, seam.PermissionTierProject)
	params := Params{Command: "cmd.exe", Args: []string{"/d", "/c", "echo started>started.txt"}}
	prepared, err := tool.Prepare(ctx, params)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != codeProjectReadBoundaryUnavailable ||
		typed.UnderlyingCause.Type != "windows_project_read_backend_unavailable" ||
		typed.Fallback != seam.FallbackNever {
		t.Fatalf("expected typed Project refusal with no fallback, got %v", err)
	}
	if prepared.Spec.Executable != "" || prepared.Release != nil {
		t.Fatal("refused command produced a launch specification")
	}
	output := logs.String()
	if strings.Count(output, "exec project read boundary refused") != 1 ||
		!strings.Contains(output, "mechanism=none") ||
		!strings.Contains(output, "effect=none") {
		t.Fatalf("missing refusal receipt: %s", output)
	}
	t.Logf("typed refusal %s, cause %s; no launch specification", typed.Code, typed.UnderlyingCause.Type)
}

func TestWindowsProjectExecDoesNotUseLegacyContainerRoute(t *testing.T) {
	tool := NewWithRuntimeResolver(nil, nil, &sandbox.Confiner{}).WithContainerMode(&ContainerMode{
		Select: func(context.Context, string) (seam.AgentSandbox, seam.EgressMode) {
			return seam.AgentSandbox{Mode: seam.SandboxContainer}, seam.EgressDefault
		},
	})
	ctx := agentCtx(context.Background(), t.TempDir(), seam.PermissionTierProject)
	execution := tools.ExecutionContextFrom(ctx)
	execution.ReadProjectBoundary = func(context.Context, string, seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		t.Fatal("container policy reached LPAC preparation")
		return nil, nil
	}
	_, err := tool.Prepare(tools.WithExecutionContext(ctx, execution), Params{Command: "echo unreachable"})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != codeProjectReadBoundaryUnavailable {
		t.Fatalf("expected typed Project refusal, got %v", err)
	}
}
