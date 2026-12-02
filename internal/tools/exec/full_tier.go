package exec

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Full access means the command runs as the operator would run it (project lead,
// 2026-11-10: an assistant that cannot use `gh` after the operator signed in
// is useless as a development assistant): the operator's own shell, the whole
// environment, the operator's credential stores, no OS sandbox, and output
// exactly as the command printed it. Cost: a Full-tier agent's command can
// read and change anything the operator can, and its output reaches the
// model unmasked. The lower tiers keep the sandbox, the credential-filtered
// environment and the output masking.

// operatorShell is the operator's login shell on macOS and Linux ($SHELL), or
// "" when there is none to use; Windows keeps the runtime table's default.
func operatorShell() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		return ""
	}
	if info, err := os.Stat(shell); err != nil || info.IsDir() {
		return ""
	}
	return shell
}

func logFullTierLaunch(ctx context.Context, agent, executable, cwd string) {
	slog.InfoContext(ctx, "exec: full access command runs unconfined", "module", "tools.exec", "receipt", true,
		"agent", agent, "tier", "full", "decision", "no_sandbox_operator_environment",
		"cause", "full access runs commands as the operator: own shell, whole environment, own credentials",
		"executable", filepath.Base(executable), "workdir", cwd)
}

// commandOutput is a command's output as the agent receives it, with UTF-16LE
// text from Windows tools decoded (output_utf16.go). Under full
// access it is the output itself: nobody asked for it to be masked, and the
// operator sees the same text in a terminal. The lower tiers keep the
// credential-shaped-value masking and its receipt.
func commandOutput(ctx context.Context, stdout, stderr string) (string, string) {
	stdout, stderr = decodeWindowsText(ctx, "stdout", stdout), decodeWindowsText(ctx, "stderr", stderr)
	if tools.ExecutionContextFrom(ctx).PermissionTier.Tier == seam.PermissionTierFull {
		return stdout, stderr
	}
	out, outCount := diag.RedactText(stdout)
	errText, errCount := diag.RedactText(stderr)
	redactions := outCount + errCount
	recordExecOutputRedaction(ctx, redactions)
	if redactions > 0 {
		errText += fmt.Sprintf("\n[Gormlin redacted %d credential-shaped value(s) from command output.]\n", redactions)
	}
	return out, errText
}
