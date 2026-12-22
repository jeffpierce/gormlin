//go:build windows

package portablepwsh

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

const (
	hookFile        = "GormlinStartupHook.dll"
	hookKeyVariable = "GORMLIN_HKCU_KEY" // also read in StartupHook.cs
	runtimeConfig   = "pwsh.runtimeconfig.json"
	hookTimeout     = 2 * time.Minute
)

//go:embed StartupHook.cs
var hookSource []byte

func hookSourceSHA256() string {
	sum := sha256.Sum256(hookSource)
	return hex.EncodeToString(sum[:])
}

// installHook compiles the startup hook with the PowerShell just unpacked into
// tree (so the repository holds no binary and needs no .NET SDK), proves that
// this pwsh starts with it, and names it in pwsh.runtimeconfig.json.
func (m *Manager) installHook(ctx context.Context, staging, tree string) error {
	source, hook := filepath.Join(staging, "StartupHook.cs"), filepath.Join(tree, hookFile)
	if err := os.WriteFile(source, hookSource, 0o600); err != nil {
		return err
	}
	if _, err := runPwsh(ctx, staging, tree,
		"$ErrorActionPreference = 'Stop'; Add-Type -LiteralPath $env:GORMLIN_HOOK_SOURCE -OutputAssembly $env:GORMLIN_HOOK_OUTPUT -OutputType Library",
		"GORMLIN_HOOK_SOURCE="+source, "GORMLIN_HOOK_OUTPUT="+hook); err != nil {
		return fmt.Errorf("compile the startup hook: %w", err)
	}
	if err := m.proveHook(ctx, staging, tree, hook); err != nil {
		return err
	}
	// From here pwsh.exe starts only from its published folder, where the
	// path written now exists.
	return nameHook(filepath.Join(tree, runtimeConfig), filepath.Join(m.dir(), hookFile))
}

// proveHook starts the new pwsh with the hook and a throwaway key: it must
// report its version and must not see HKCU:\Environment.
func (m *Manager) proveHook(ctx context.Context, staging, tree, hook string) error {
	key := m.hkcuKey + strings.TrimPrefix(filepath.Base(staging), ".")
	created, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	created.Close()
	defer func() {
		if err := deleteKeyTree(registry.CURRENT_USER, key); err != nil {
			m.log.Warn("project PowerShell probe key not removed", "module", moduleName, "key", key, "cause", err.Error())
		}
	}()
	out, err := runPwsh(ctx, staging, tree, `"$($PSVersionTable.PSVersion) $(Test-Path HKCU:\Environment)"`,
		"DOTNET_STARTUP_HOOKS="+hook, hookKeyVariable+"="+key)
	if err != nil {
		return fmt.Errorf("start PowerShell with the hook: %w", err)
	}
	if want := m.release.Version + " False"; out != want {
		return fmt.Errorf("PowerShell with the hook answered %q, want %q", out, want)
	}
	return nil
}

// nameHook adds the hook to the runtime configuration only this pwsh reads.
func nameHook(config, hook string) error {
	raw, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s: %w", runtimeConfig, err)
	}
	options, _ := doc["runtimeOptions"].(map[string]any)
	properties, _ := options["configProperties"].(map[string]any)
	if properties == nil {
		return fmt.Errorf("%s has no runtimeOptions.configProperties", runtimeConfig)
	}
	properties["STARTUP_HOOKS"] = hook
	if raw, err = json.MarshalIndent(doc, "", "  "); err != nil {
		return err
	}
	return os.WriteFile(config, raw, 0o600)
}

// runPwsh runs one script of ours in the new pwsh with a bare environment and
// returns its trimmed output.
func runPwsh(ctx context.Context, staging, tree, script string, env ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(tree, "pwsh.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = staging
	cmd.Env = append(env, "TEMP="+staging, "TMP="+staging, "POWERSHELL_TELEMETRY_OPTOUT=1", "NO_COLOR=1")
	for _, name := range []string{"SystemRoot", "SystemDrive", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "ProgramFiles", "ProgramData"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.WaitDelay = 5 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if ctx.Err() != nil {
		return "", fmt.Errorf("no answer within %s", hookTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.ToValidUTF8(text[:min(len(text), 500)], ""))
	}
	return text, nil
}

// deleteKeyTree removes key and everything under it.
func deleteKeyTree(root registry.Key, path string) error {
	key, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := deleteKeyTree(root, path+`\`+name); err != nil {
			return err
		}
	}
	return registry.DeleteKey(root, path)
}
