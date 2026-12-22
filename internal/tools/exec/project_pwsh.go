package exec

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// SourceGormlin marks the PowerShell Gormlin downloads for Project commands.
const SourceGormlin Source = "gormlin-portable"

// ProjectShell is the ready PowerShell a Project command on Windows runs in.
type ProjectShell struct {
	Pwsh string
	// HookEnv lets that PowerShell start where the sandbox denies
	// HKCU\Environment (portablepwsh.Runtime.HookEnv). Today's sandbox does
	// not deny it, so nothing sets this yet.
	HookEnv []string
}

// ProjectPwsh returns that PowerShell, downloading it the first time.
// progress gets short status lines while it does.
type ProjectPwsh func(ctx context.Context, progress func(string)) (ProjectShell, error)

// runtimeFor picks the interpreter for one shell command. Project commands on
// Windows run in Gormlin's own PowerShell whatever pwsh the runtime table
// found or the operator set: a Store pwsh's children leave the job, so when
// ours is not available the command is refused, never run in another one.
func (t *Tool) runtimeFor(ctx context.Context, id ID) (Runtime, error) {
	if id == Pwsh && t.projectPwsh != nil && tools.ExecutionContextFrom(ctx).PermissionTier.Tier == seam.PermissionTierProject {
		shell, err := t.projectPwsh(ctx, func(note string) { toolprogress.Report(ctx, note) })
		if err != nil {
			return Runtime{}, err
		}
		slog.InfoContext(ctx, "exec: project command uses Gormlin's own PowerShell", "module", moduleName, "receipt", true,
			"tier", "project", "path", shell.Pwsh, "source", string(SourceGormlin))
		return Runtime{ID: Pwsh, Path: shell.Pwsh, Source: SourceGormlin, Argv: argvPwsh}, nil
	}
	table, err := t.tableFor(ctx)
	if err != nil {
		return Runtime{}, fmt.Errorf("exec: resolve runtime table: %w", err)
	}
	return table.Get(id)
}
