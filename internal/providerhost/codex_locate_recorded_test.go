package providerhost

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// The recorded tier reads the nested CODEX_CLI_PATH assignment wherever the
// Codex app wrote it, in either TOML string form.
func TestCodexCLIPathFromConfigFindsNestedKey(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "codex.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	body := "model = \"gpt\"\n\n[mcp_servers.node_repl.env]\nCODEX_CLI_PATH = '" + exe + "'\nOTHER = \"x\"\n"
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := codexCLIPathFromConfig(cfg)
	if !ok || got != exe {
		t.Fatalf("literal string: got %q ok=%v, want %q", got, ok, exe)
	}
	doubled := "[mcp_servers.node_repl.env]\nCODEX_CLI_PATH = \"" + filepathDouble(exe) + "\"\n"
	if err := os.WriteFile(cfg, []byte(doubled), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok = codexCLIPathFromConfig(cfg)
	if !ok || got != exe {
		t.Fatalf("basic string: got %q ok=%v, want %q", got, ok, exe)
	}
	if _, ok := codexCLIPathFromConfig(filepath.Join(dir, "absent.toml")); ok {
		t.Fatal("an absent config must not resolve")
	}
}

func filepathDouble(p string) string {
	out := make([]byte, 0, len(p)*2)
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, p[i])
	}
	return string(out)
}

// On a host whose Codex app recorded its path, the full search must resolve
// it. Elsewhere this skips; it never asserts an absent install.
func TestLocateCodexResolvesRecordedPathOnThisHost(t *testing.T) {
	candidate, source := recordedCodexCandidate()
	if candidate == "" {
		t.Skip("no recorded Codex path on this host")
	}
	result := locateCodexExecutable(slog.Default(), "test")
	if result.Path == "" {
		t.Fatalf("recorded path %q (%s) exists but the search resolved nothing", candidate, source)
	}
	t.Logf("resolved %q from %s", result.Path, source)
}
