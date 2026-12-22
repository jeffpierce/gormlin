//go:build windows

package exec

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
)

const machineEnvironment = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`

// secretName matches variable names people give to keys and passwords.
var secretName = regexp.MustCompile(`(?i)(^|_)(api_?key|key|token|secret|password|passwd|pat)$`)

// CheckMachineSecrets refuses while a machine-wide variable looks like a
// secret: every program can read those, and closing them needs an administrator.
func CheckMachineSecrets() error {
	names, err := machineSecretNames()
	if err != nil {
		return fmt.Errorf("check the machine's environment variables: %w", err)
	}
	if len(names) > 0 {
		return fmt.Errorf("the machine-wide environment variable %s looks like a credential, and Windows lets every program read those; move it to your own user variables", strings.Join(names, ", "))
	}
	return nil
}

func machineSecretNames() ([]string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, machineEnvironment, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	names, err := key.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	return secretNames(names), nil
}

func secretNames(names []string) []string {
	listed := withheldCredentialNames()
	var out []string
	for _, name := range names {
		if _, ok := listed[strings.ToUpper(name)]; ok || secretName.MatchString(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// projectProgram settles which program a Project command starts and what it
// needs to read: Gormlin's own PowerShell comes first on PATH and answers to
// the bare name pwsh, because a Store PowerShell cannot start in the sandbox.
func (t *Tool) projectProgram(ctx context.Context, runtimeID, executable string) (sandbox.Request, error) {
	out := sandbox.Request{Executable: executable}
	name := strings.ToLower(strings.TrimSuffix(strings.ToLower(filepath.Base(executable)), ".exe"))
	if runtimeID == string(WSL) || name == "wsl" {
		return out, projectRefusal(ctx, "wsl_refused", "WSL runs outside the Windows sandbox, so it cannot be held to the Project read boundary; use another runtime or Full mode", nil)
	}
	bare := name == "pwsh" && filepath.Base(executable) == executable
	if t.projectPwsh != nil {
		shell, err := t.projectPwsh(ctx, func(note string) { toolprogress.Report(ctx, note) })
		switch {
		case err == nil:
			if bare {
				out.Executable = shell.Pwsh
			}
			dir := filepath.Dir(shell.Pwsh)
			out.ReadOnly = append(out.ReadOnly, dir)
			out.ExtraEnv = append(shell.HookEnv, "PATH="+dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
		case bare || runtimeID == string(Pwsh):
			return out, err
		default:
			slog.WarnContext(ctx, "project command starts without Gormlin's PowerShell on its PATH", "module", moduleName, "receipt", true,
				"cause", err.Error(), "effect", "pwsh started by this command will fail")
		}
	}
	path := out.Executable
	if found, err := osexec.LookPath(path); err == nil {
		path = found
	}
	if storeApp(path) {
		return out, projectRefusal(ctx, "store_app_refused", fmt.Sprintf("%q is a Microsoft Store app, and Windows does not start those in the Project sandbox; for PowerShell, use the name pwsh and Gormlin's own copy runs", path), nil)
	}
	return out, nil
}

// storeApp reports a program that starts as a Store package: the package's own
// file, or the App Execution Alias that stands for it.
func storeApp(path string) bool {
	return strings.Contains(strings.ToLower(filepath.ToSlash(path)), "/windowsapps/")
}
