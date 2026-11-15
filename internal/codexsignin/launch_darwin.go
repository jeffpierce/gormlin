//go:build darwin

package codexsignin

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/signinterminal"
)

// Launch writes the login script and opens it in Terminal. Terminal starts a
// fresh login shell, so CODEX_HOME is exported by the script itself for that
// one process tree; nothing is inherited from Gormlin's own environment.
func Launch(ctx context.Context, plan Plan) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !launchable(plan.Executable) || !launchable(plan.CodexHome) {
		return refuse(CausePathNotLaunchable, nil)
	}
	path, err := signinterminal.Script(shellScript(plan))
	if err != nil {
		return refuse(CauseTerminalFailed, err)
	}
	first := procspawn.CommandContext(ctx, "/usr/bin/open", path).Run()
	if first == nil {
		return nil
	}
	second := procspawn.CommandContext(ctx, "/usr/bin/open", "-a", "Terminal", path).Run()
	if second == nil {
		return nil
	}
	signinterminal.Remove(path)
	return refuse(CauseTerminalFailed, fmt.Errorf("open failed (%v); Terminal fallback failed (%w)", first, second))
}
