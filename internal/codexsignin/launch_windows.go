//go:build windows

package codexsignin

import (
	"context"
	"os"
	osexec "os/exec"
	"strings"
	"syscall"
)

// Launch opens `cmd.exe /c start "<title>" cmd.exe /k <codex> login` with
// CODEX_HOME set on the child environment. `start` hands that environment to
// the new console, so only this window's Codex sees the account's home; the
// Gormlin process environment is not changed. `/k` keeps the window open so
// the operator can read how login ended.
func Launch(ctx context.Context, plan Plan) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !launchable(plan.Executable) || !launchable(plan.CodexHome) {
		return refuse(CausePathNotLaunchable, nil)
	}
	argv := append([]string{"/c", "start", WindowTitle, "cmd.exe", "/k", plan.Executable}, plan.Arguments...)
	command := osexec.CommandContext(ctx, "cmd.exe", argv...)
	command.Env = withCodexHome(os.Environ(), plan.CodexHome)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole | createNewProcessGroup}
	if err := command.Start(); err != nil {
		return refuse(CauseLauncherAbsent, err)
	}
	go func() { _ = command.Wait() }()
	return nil
}

// withCodexHome replaces any inherited CODEX_HOME (Windows names are
// case-insensitive) with the account's home.
func withCodexHome(base []string, home string) []string {
	out := make([]string, 0, len(base)+1)
	for _, pair := range base {
		name, _, _ := strings.Cut(pair, "=")
		if strings.EqualFold(name, "CODEX_HOME") {
			continue
		}
		out = append(out, pair)
	}
	return append(out, "CODEX_HOME="+home)
}

const (
	createNewConsole      = 0x00000010
	createNewProcessGroup = 0x00000200
)
