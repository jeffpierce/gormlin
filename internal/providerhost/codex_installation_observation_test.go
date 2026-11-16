package providerhost

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func TestManagedInstallationRecoversFromRemovedVersion(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("desktop-managed Codex version directories are Windows-specific")
	}
	root := filepath.Join(t.TempDir(), "OpenAI", "Codex", "bin")
	old := writeManagedCodex(t, root, "old", "old")
	current := writeManagedCodex(t, root, "new", "new")
	if err := os.RemoveAll(filepath.Dir(old)); err != nil {
		t.Fatal(err)
	}
	writeCodexConfig(t, current)
	t.Setenv("CODEX_CLI_PATH", old)
	result := resolveCodexInstallation(providerconfig.NativeInstallation{Kind: providerconfig.InstallationCodexDesktop, Path: root}, slog.Default(), "removed-version")
	if result.Path != current {
		t.Fatalf("resolved %q; want current config path %q", result.Path, current)
	}
}

func TestManagedInstallationPrefersCurrentConfigWhenVersionsRemain(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("desktop-managed Codex version directories are Windows-specific")
	}
	root := filepath.Join(t.TempDir(), "OpenAI", "Codex", "bin")
	older := writeManagedCodex(t, root, "version-a", "a")
	current := writeManagedCodex(t, root, "version-b", "b")
	setDirectoryTime(t, filepath.Dir(older), time.Now().Add(time.Hour))
	writeCodexConfig(t, current)
	t.Setenv("CODEX_CLI_PATH", older)
	result := resolveCodexInstallation(providerconfig.NativeInstallation{Kind: providerconfig.InstallationCodexDesktop, Path: root}, slog.Default(), "config-precedence")
	if result.Path != current {
		t.Fatalf("resolved %q; want config-selected %q", result.Path, current)
	}
}

func TestManagedInstallationDoesNotEscapeSelectedRoot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("desktop-managed Codex version directories are Windows-specific")
	}
	base := t.TempDir()
	selectedRoot := filepath.Join(base, "first", "OpenAI", "Codex", "bin")
	otherRoot := filepath.Join(base, "second", "OpenAI", "Codex", "bin")
	selected := writeManagedCodex(t, selectedRoot, "selected", "selected")
	_ = writeManagedCodex(t, otherRoot, "other", "other")
	writeCodexConfig(t, filepath.Join(otherRoot, "other", "codex.exe"))
	t.Setenv("CODEX_CLI_PATH", filepath.Join(otherRoot, "other", "codex.exe"))
	result := resolveCodexInstallation(providerconfig.NativeInstallation{Kind: providerconfig.InstallationCodexDesktop, Path: selectedRoot}, slog.Default(), "install-isolation")
	if result.Path != selected {
		t.Fatalf("resolved outside selected install: got %q, want %q", result.Path, selected)
	}
}

func TestEntrypointWrapperRetargetIsResolvedAtCall(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("this wrapper observation uses a Windows cmd locator")
	}
	// A wrapper's payload is a Codex executable; the retarget moves it from one
	// version folder to another, the way an update rewrites the wrapper.
	dir := t.TempDir()
	first := filepath.Join(dir, "first", "codex.exe")
	second := filepath.Join(dir, "second", "codex.exe")
	wrapper := filepath.Join(dir, "codex.cmd")
	for _, path := range []string{first, second} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("MZ"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeWrapper(t, wrapper, "%~dp0\\first\\codex.exe")
	selection := providerconfig.NativeInstallation{Kind: providerconfig.InstallationEntrypoint, Path: wrapper}
	if got := resolveCodexInstallation(selection, slog.Default(), "wrapper-before"); got.Path != first || got.Installation.Path != wrapper {
		t.Fatalf("first resolution got %+v; want executable %q and locator %q", got, first, wrapper)
	}
	writeWrapper(t, wrapper, "%~dp0\\second\\codex.exe")
	if got := resolveCodexInstallation(selection, slog.Default(), "wrapper-after"); got.Path != second || got.Installation.Path != wrapper {
		t.Fatalf("retargeted resolution got %+v; want executable %q and locator %q", got, second, wrapper)
	}
}

func TestLocateCodexPreservesUnixSymlinkInstallation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew and Unix package-manager entrypoints use symlinks")
	}
	root := t.TempDir()
	home := filepath.Join(root, "profile")
	search := filepath.Join(root, "bin")
	if err := os.MkdirAll(search, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "versions", "codex")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(search, "codex")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", search)
	t.Setenv(codexCLIPathKey, "")
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	result := locateCodexExecutable(slog.Default(), "symlink-discovery")
	if result.Path != resolvedTarget || result.Installation.Kind != "entrypoint" || result.Installation.Path != link {
		t.Fatalf("symlink search = %+v; want canonical executable %q and stable locator %q", result, resolvedTarget, link)
	}
}

func writeManagedCodex(t *testing.T, root, version, content string) string {
	t.Helper()
	path := filepath.Join(root, version, "codex.exe")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeCodexConfig(t *testing.T, candidate string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	config := filepath.Join(home, codexConfigDir, codexConfigFile)
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[mcp_servers.node_repl.env]\nCODEX_CLI_PATH = '"+candidate+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setDirectoryTime(t *testing.T, path string, modified time.Time) {
	t.Helper()
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

func writeWrapper(t *testing.T, path, target string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("@echo off\r\n\""+target+"\" %*\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
