//go:build windows

package claudecode

// The visible-terminal launch of contracts/catalog/claude-code-setup.v1.md. The
// Claude Code sign-in is an INTERACTIVE flow the user completes: it prints a URL,
// takes a pasted code, and writes its own credential file. So this launch is
// deliberately not an exec-and-capture — it opens a real console window, hands the
// user the CLI in it, and returns as soon as that window exists.
//
// Nothing here reads the window's output, and nothing here touches the credential
// file the CLI writes afterwards. The receipt says the process was launched; a
// later gormlin.credential-discovery.v1 read is how the page learns the outcome.

import (
	"context"
	osexec "os/exec"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LaunchTerminal opens `cmd.exe /c start "<title>" cmd.exe /k <executable>
// <args...>`: `start` creates the new console window, and `/k` keeps it open after
// the CLI exits so the user can read what happened instead of watching it vanish.
//
// executable has already passed shellSafePath (setup.go), because cmd.exe
// re-parses its own command line. No path or argument here originated in a page.
func LaunchTerminal(ctx context.Context, executable string, args []string) error {
	if !shellSafePath(executable) {
		return refuse("signin-launch", seam.RefusalPolicyHold, DetailPathNotLaunchable, nil)
	}
	for _, arg := range args {
		if !shellSafePath(arg) {
			return refuse("signin-launch", seam.RefusalPolicyHold, DetailPathNotLaunchable, nil)
		}
	}
	argv := append([]string{"/c", "start", signInWindowTitle, "cmd.exe", "/k", executable}, args...)
	command := osexec.CommandContext(ctx, "cmd.exe", argv...)
	// The new console is the point: it must not inherit this GUI process's hidden
	// window station behaviour, and it must survive this command's return.
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole | createNewProcessGroup}
	if err := command.Start(); err != nil {
		return refuse("signin-launch", seam.RefusalDependencyUnavailable, DetailLauncherAbsent, err)
	}
	// cmd.exe /c start returns as soon as it has spawned the window. Reap it so no
	// zombie handle is held; the sign-in window itself is independent of it.
	go func() { _ = command.Wait() }()
	return nil
}

// The two Windows creation flags this launch needs. They are spelled here rather
// than imported so this file does not depend on the shell package.
const (
	createNewConsole      = 0x00000010
	createNewProcessGroup = 0x00000200
)
