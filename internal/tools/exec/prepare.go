package exec

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/sandbox/container"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// Prepared is the one resolved process description used by both foreground
// exec.run and the later command-job adapter. Spec.Env is an in-memory launch
// input only; callers must not persist or log it.
type Prepared struct {
	Spec             seam.JobProcessSpec
	RequestedRuntime string
	Runtime          string
	CWD              string
	// Container is set when the calling agent runs in a container sandbox;
	// Spec then starts the container runtime CLI.
	Container *container.Launch
}

// Prepare resolves workspace, runtime, direct-vs-shell argv, and the
// policy-filtered environment without starting a process. Non-empty Args
// intentionally bypasses runtime lookup exactly as foreground Run does.
func (t *Tool) Prepare(ctx context.Context, p Params) (Prepared, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(p.Command) == "" {
		return Prepared{}, errors.New("exec: command is required")
	}

	cwd := strings.TrimSpace(p.Workdir)
	root := workspace.RootFromContext(ctx).Path
	if cwd == "" {
		cwd = root
	} else if !filepath.IsAbs(cwd) && root != "" {
		// A relative workdir means the workspace, not Gormlin's own process
		// directory; the permission tier checked this same joined path.
		cwd = filepath.Join(root, cwd)
	}
	if cwd == "" {
		return Prepared{}, fmt.Errorf("exec: no workdir supplied and no workspace root resolvable")
	}

	// Sandbox mode switch: a container agent never reaches the host runtime table.
	if hostEnv, _ := sandboxEnvWithNames(); t.containers != nil {
		if prepared, ok, err := t.prepareContainer(ctx, p, root, cwd, hostEnv); ok {
			return prepared, err
		}
	}

	requestedRuntime := p.Runtime
	runtimeID := ""
	executable := p.Command
	args := append([]string(nil), p.Args...)
	if len(p.Args) == 0 {
		table, err := t.tableFor(ctx)
		if err != nil {
			return Prepared{}, fmt.Errorf("exec: resolve runtime table: %w", err)
		}
		runtimeID = requestedRuntime
		if runtimeID == "" {
			runtimeID = string(defaultRuntimeID())
		}
		r, err := table.Get(ID(runtimeID))
		if err != nil {
			return Prepared{}, err
		}
		executable = r.Path
		args = r.Argv(p.Command)
	}

	childEnv, withheldNames := sandboxEnvWithNames()
	execution := tools.ExecutionContextFrom(ctx)
	operationID := execution.OperationID
	if operationID == "" {
		operationID = seam.NewOpaqueID()
	}
	slog.InfoContext(ctx, "exec child environment credentials withheld",
		"module", "tools.exec", "operation_id", string(operationID),
		"decision", "withhold", "cause", "provider credential isolation",
		"withheld_names", withheldNames, "receipt", true)

	return Prepared{
		Spec: seam.JobProcessSpec{
			Executable: executable,
			Args:       args,
			Env:        childEnv,
			Workdir:    cwd,
		},
		RequestedRuntime: requestedRuntime,
		Runtime:          runtimeID,
		CWD:              cwd,
	}, nil
}
