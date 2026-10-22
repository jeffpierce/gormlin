package exec

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPwshProbeSkipsAliasAndSelectsLaunchableCandidate(t *testing.T) {
	root := t.TempDir()
	aliasDir := filepath.Join(root, "WindowsApps")
	brokenDir := filepath.Join(root, "BrokenPowerShell")
	realDir := filepath.Join(root, "PowerShell")
	for _, dir := range []string{aliasDir, brokenDir, realDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(aliasDir, "pwsh.exe")
	broken := filepath.Join(brokenDir, "pwsh.exe")
	real := filepath.Join(realDir, "pwsh.exe")
	if err := os.WriteFile(alias, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("candidate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("broken candidate"), 0o600); err != nil {
		t.Fatal(err)
	}
	var launched []string
	path, desc, ok := choosePwshCandidate(pwshCandidatePaths(aliasDir+";"+brokenDir+";"+realDir, nil), func(p string) error {
		launched = append(launched, p)
		if p == broken {
			return fmt.Errorf("launch failed")
		}
		return nil
	})
	if !ok || path != real || desc != "" || len(launched) != 2 || launched[0] != broken || launched[1] != real {
		t.Fatalf("probe = (%q, %q, %v), launched=%v; want broken then real candidate", path, desc, ok, launched)
	}
}

func TestPwshCandidatesIncludeRegisteredInstallAndDeduplicate(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "custom", "PowerShell")
	got := pwshCandidatePaths(root, []string{install, install})
	if len(got) != 2 || got[0] != filepath.Join(root, "pwsh.exe") || got[1] != filepath.Join(install, "pwsh.exe") {
		t.Fatalf("candidate paths = %v", got)
	}
}

func TestPwshProbeFailureBecomesTypedUnresolved(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "pwsh.exe")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	selected, desc, ok := choosePwshCandidate([]string{path}, func(string) error {
		t.Fatal("zero-byte alias must not be launched")
		return nil
	})
	if ok || selected != "" || !strings.Contains(desc, path) || !strings.Contains(desc, "zero-byte") {
		t.Fatalf("unavailable probe = (%q, %q, %v)", selected, desc, ok)
	}
	table := newTable()
	table.setUnresolved(Pwsh, desc)
	_, err := table.Get(Pwsh)
	var unresolved *UnresolvedError
	if !errors.As(err, &unresolved) || unresolved.ConfigKey != "tools.exec_runtimes.pwsh" || !strings.Contains(err.Error(), "zero-byte") {
		t.Fatalf("typed unavailable = %v", err)
	}
	configured := newTable()
	err = resolveOne(&configured, slog.Default(), Config{Overrides: map[ID]string{Pwsh: path}}, Pwsh, probePwsh, argvPwsh)
	var overrideErr *ConfigOverrideError
	if !errors.As(err, &overrideErr) || overrideErr.ConfigKey != "tools.exec_runtimes.pwsh" || !strings.Contains(err.Error(), "zero-byte") {
		t.Fatalf("configured alias accepted or untyped: %v", err)
	}
}
