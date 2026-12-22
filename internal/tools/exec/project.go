package exec

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const codeProjectSandboxRefused = seam.CodeProjectReadBoundaryUnavailable

// sandboxShellNotice explains the one failure whose own text helps nobody: the
// shell of an older Git for Windows cannot start in an app container, so git
// hooks, git's own shell scripts and Git Bash fail in a Project command.
func sandboxShellNotice(stdout, stderr string) string {
	for _, text := range []string{stdout, stderr} {
		if strings.Contains(text, `\BaseNamedObjects\msys-2.0`) && strings.Contains(text, "0xC0000022") {
			return "The shell in this version of Git for Windows cannot start in Project mode's sandbox, so Git hooks, Git's own shell scripts and Git Bash do not run here. Git for Windows 2.98 or later can. Until it is updated, run this command in Full mode."
		}
	}
	return ""
}

const signInAdvice = "Project mode keeps your saved sign-ins from commands, so git cannot sign in here. Public repositories work. Run this in Full mode for a private one or to push."

// signInNotice says why git found no sign-in when git did not. Git says it
// through its own shell (sandbox/project_env.go), and the shell of an older Git
// for Windows ends in the sandbox without a word.
func signInNotice(ctx context.Context, stdout, stderr string) string {
	text := stdout + stderr
	if tools.ExecutionContextFrom(ctx).PermissionTier.Tier == seam.PermissionTierProject && strings.Contains(text, "terminal prompts disabled") && !strings.Contains(text, "Project mode keeps your saved sign-ins") {
		return signInAdvice
	}
	return ""
}

const sharedGitAdvice = "This project is a linked git worktree. Its repository's git folder is outside the project, and Project mode only reads it. Committing from a linked worktree, and any other git command that writes to the repository (add, fetch, branch), needs Full mode; status, log and diff work here."

// sharedGitNotice says what git's own message about a refused write does not:
// which mode the command needs. Git names the file it could not write.
func sharedGitNotice(sharedGit, stdout, stderr string) string {
	if sharedGit == "" {
		return ""
	}
	folder := strings.ToLower(filepath.ToSlash(sharedGit))
	for _, text := range []string{stderr, stdout} {
		for line := range strings.Lines(strings.ToLower(filepath.ToSlash(text))) {
			if strings.Contains(line, folder) && (strings.Contains(line, "permission denied") || strings.Contains(line, "read-only file system") || strings.Contains(line, "operation not permitted")) {
				return sharedGitAdvice
			}
		}
	}
	return ""
}

// projectRefusal refuses a Project command before anything runs. The message
// says what failed and why; no weaker boundary is tried.
func projectRefusal(ctx context.Context, reason, message string, err error) error {
	if err != nil {
		message += ": " + err.Error()
	}
	message = strings.TrimSuffix(message, ".") + "."
	execution := tools.ExecutionContextFrom(ctx)
	slog.WarnContext(ctx, "sandbox Project command refused", "module", "sandbox", "receipt", true,
		"agent", execution.StandingAgentID, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"cause_type", reason, "cause", message, "code", codeProjectSandboxRefused, "effect", seam.EffectNone)
	return seam.TypedError{Code: codeProjectSandboxRefused, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "tools.exec.project", Type: reason, Message: message}}
}

func (t *Tool) projectBoundary(ctx context.Context, root, cwd string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
	if root == "" || t.confiner == nil || t.confiner.ReadProjectBoundary == nil {
		return nil, projectRefusal(ctx, "project_boundary_unavailable", "The host could not supply the Project-mode read boundary", nil)
	}
	boundary, err := t.confiner.ReadProjectBoundary(ctx, root, agent)
	if err != nil || boundary == nil || boundary.Root == "" {
		return nil, projectRefusal(ctx, "project_boundary_unavailable", "The host could not resolve the Project-mode read boundary", err)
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
		return nil, projectRefusal(ctx, "working_directory_refused", "The command needs an existing working directory inside the Project folder", err)
	}
	return boundary, nil
}
