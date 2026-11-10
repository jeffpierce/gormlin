package exec

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
)

// Full access means the command runs as the operator would run it (Jeff,
// 2026-11-10: an assistant that cannot use `gh` after the operator signed in
// is useless as a development assistant): the operator's own shell, the whole
// environment, the operator's credential stores, and no OS sandbox. Cost: a
// Full-tier agent's command can read and change anything the operator can.
// The lower tiers keep the sandbox and the credential-filtered environment.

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
