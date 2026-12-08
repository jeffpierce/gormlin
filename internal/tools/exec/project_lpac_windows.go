package exec

import (
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (t *Tool) checkWindowsProjectRoute(ctx context.Context, execution tools.ExecutionContext) error {
	if t.confiner == nil || execution.ReadProjectBoundary == nil {
		return t.refuseWindowsProjectExec(ctx, execution, errors.New("the host Project policy reader or OS confiner is unavailable"))
	}
	if t.containers != nil {
		policy, egress := t.containers.Select(ctx, string(execution.StandingAgentID))
		if policy.Mode == seam.SandboxContainer || (egress != "" && egress != seam.EgressDefault) {
			return t.refuseWindowsProjectExec(ctx, execution, errors.New("the selected container or egress policy cannot use the LPAC backend"))
		}
	} else if t.confiner.Security != nil && t.confiner.Sandbox(string(execution.StandingAgentID)).Mode == seam.SandboxContainer {
		return t.refuseWindowsProjectExec(ctx, execution, errors.New("the selected container cannot enforce the Project read boundary"))
	}
	return nil
}

func (t *Tool) prepareWindowsProject(ctx context.Context, execution tools.ExecutionContext, root, runtimeID string, spec *seam.JobProcessSpec) (func(), error) {
	exeName := filepath.Base(spec.Executable)
	if runtimeID == string(WSL) || strings.EqualFold(exeName, "wsl.exe") || strings.EqualFold(exeName, "wsl") {
		return nil, t.refuseWindowsProjectExec(ctx, execution, errors.New("WSL cannot enforce the Windows Project read boundary"))
	}
	boundary, err := execution.ReadProjectBoundary(ctx, root, execution.StandingAgentID)
	if err != nil {
		return nil, t.refuseWindowsProjectExec(ctx, execution, err)
	}
	if boundary == nil || !filepath.IsAbs(boundary.Root) {
		return nil, t.refuseWindowsProjectExec(ctx, execution, errors.New("the Project policy returned no absolute root"))
	}
	// Only the operator's resolved shell and locally installed Go toolchain
	// can contribute tool roots. Arbitrary args and executable paths cannot.
	toolRoots, goBin, err := lpacToolRoots(runtimeID, spec)
	if err != nil {
		return nil, t.refuseWindowsProjectExec(ctx, execution, err)
	}
	release, err := t.confiner.PrepareLPAC(spec, *boundary, toolRoots, seam.WindowsLPACLaunch{
		Agent: execution.StandingAgentID, OperationID: execution.OperationID, ToolCallID: execution.ToolCallID,
	})
	if err != nil {
		return nil, t.refuseWindowsProjectExec(ctx, execution, err)
	}
	if goBin != "" {
		spec.Env = append(spec.Env, "PATH="+goBin+";"+os.Getenv("PATH"))
	}
	return release, nil
}

func lpacToolRoots(runtimeID string, spec *seam.JobProcessSpec) ([]string, string, error) {
	var roots []string
	systemCmd := runtimeID == string(Cmd) && strings.EqualFold(spec.Executable, filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	if runtimeID != "" && !systemCmd {
		actual, err := filepath.EvalSymlinks(spec.Executable)
		if err != nil {
			return nil, "", fmt.Errorf("resolve LPAC shell: %w", err)
		}
		roots = append(roots, filepath.Dir(actual))
	}
	base := filepath.Base(spec.Executable)
	isGo := strings.EqualFold(base, "go") || strings.EqualFold(base, "go.exe")
	if runtimeID == "" && !isGo {
		return roots, "", nil
	}
	goRoot := runtime.GOROOT()
	if goRoot == "" {
		if goPath, err := osexec.LookPath("go.exe"); err == nil && filepath.IsAbs(goPath) {
			goRoot = filepath.Dir(filepath.Dir(goPath))
		}
	}
	if goRoot == "" {
		return roots, "", nil
	}
	real, err := filepath.EvalSymlinks(goRoot)
	if err != nil {
		return roots, "", nil // This build's toolchain is not present on this machine.
	}
	bin := filepath.Join(real, "bin")
	goExe := filepath.Join(bin, "go.exe")
	if _, err := os.Stat(goExe); err != nil {
		return roots, "", nil
	}
	if strings.EqualFold(spec.Executable, "go") || strings.EqualFold(spec.Executable, "go.exe") {
		spec.Executable = goExe
	}
	return append(roots, real), bin, nil
}
