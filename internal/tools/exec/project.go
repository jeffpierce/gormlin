package exec

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const codeProjectSandboxRefused seam.Code = "ERR-TOOL-PROJECT-SANDBOX-REFUSED"

func unixProject(execution tools.ExecutionContext) bool {
	return (runtime.GOOS == "linux" || runtime.GOOS == "darwin") && execution.PermissionTier.Tier == seam.PermissionTierProject
}

func projectRefusal(ctx context.Context, reason, message string, err error) error {
	execution := tools.ExecutionContextFrom(ctx)
	slog.WarnContext(ctx, "sandbox Project command refused", "module", "sandbox", "receipt", true,
		"agent", execution.StandingAgentID, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"cause_type", reason, "cause", err, "code", codeProjectSandboxRefused)
	return seam.TypedError{Code: codeProjectSandboxRefused, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "tools.exec.project", Type: reason, Message: message}}
}

func (t *Tool) projectBoundary(ctx context.Context, root, cwd string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
	if root == "" || t.confiner == nil || t.confiner.ReadProjectBoundary == nil {
		return nil, projectRefusal(ctx, "project_boundary_unavailable", "The host could not supply the Project-mode read boundary.", nil)
	}
	boundary, err := t.confiner.ReadProjectBoundary(ctx, root, agent)
	if err != nil || boundary == nil || boundary.Root == "" {
		return nil, projectRefusal(ctx, "project_boundary_unavailable", "The host could not resolve the Project-mode read boundary.", err)
	}
	realCWD, err := filepath.EvalSymlinks(cwd)
	if err == nil {
		var rel string
		rel, err = filepath.Rel(boundary.Root, realCWD)
		if err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			err = errors.New("working directory is outside the project root")
		}
	}
	if err != nil {
		return nil, projectRefusal(ctx, "working_directory_refused", "The command needs an existing working directory inside the Project folder.", fmt.Errorf("resolve working directory: %w", err))
	}
	return boundary, nil
}
