package config

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// The vendor CLIs move their directories with these variables; the seed follows.
func TestPathDefaultsFollowVendorDirectoryVariables(t *testing.T) {
	claude, codex := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codex)
	got := PathDefaults()
	if want := filepath.Join(claude, ".credentials.json"); got.ClaudeCredentialsPath != want {
		t.Fatalf("ClaudeCredentialsPath = %q, want %q", got.ClaudeCredentialsPath, want)
	}
	if got.CodexHome != codex {
		t.Fatalf("CodexHome = %q, want %q", got.CodexHome, codex)
	}
}

func TestWebSearchKeyRefusesSpacesAndControlCharacters(t *testing.T) {
	for _, bad := range []string{"two words", "line\nbreak", "tab\tkey"} {
		if validateWebSearchKey(bad) == nil {
			t.Fatalf("key %q was accepted", bad)
		}
	}
	if err := validateWebSearchKey("BSA-abc123"); err != nil {
		t.Fatalf("plain key refused: %v", err)
	}
	if err := validateWebSearchKey(""); err != nil {
		t.Fatalf("empty key (clear) refused: %v", err)
	}
}

func TestWebSearchKeySealedAtRestOpenedOnLoadAndClearedOnEmpty(t *testing.T) {
	if runtime.GOOS != "windows" {
		keyring.MockInit()
	}
	stored := Config{WebSearchBraveKey: "BSA-secret-key"}
	sealWebSearchKey(&stored)
	if !strings.HasPrefix(stored.WebSearchBraveKey, "gormsec1:") || strings.Contains(stored.WebSearchBraveKey, "BSA-secret-key") {
		t.Fatalf("not sealed: %q", stored.WebSearchBraveKey)
	}
	loaded := Config{WebSearchBraveKey: stored.WebSearchBraveKey}
	if upgrade := openWebSearchKey(&loaded); upgrade || loaded.WebSearchBraveKey != "BSA-secret-key" {
		t.Fatalf("not opened: upgrade=%v key=%q", upgrade, loaded.WebSearchBraveKey)
	}
	plain := Config{WebSearchBraveKey: "old-plain"}
	if upgrade := openWebSearchKey(&plain); !upgrade || plain.WebSearchBraveKey != "old-plain" {
		t.Fatal("a plaintext stored key must load and request an upgrade")
	}
	cleared := Config{}
	sealWebSearchKey(&cleared)
	if cleared.WebSearchBraveKey != "" {
		t.Fatalf("cleared key came back as %q", cleared.WebSearchBraveKey)
	}
}
