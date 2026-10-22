package config

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/appdata"
)

func TestDefaultsDerivePathsAndLoadBindings(t *testing.T) {
	cfg := Defaults()

	root, err := appdata.DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataRoot != root {
		t.Fatalf("DataRoot = %q, want platform data root %q", cfg.DataRoot, root)
	}
	if got, want := cfg.LedgerPath, filepath.Join(cfg.DataRoot, "ledger", "gormlin-ledger.db"); got != want {
		t.Fatalf("LedgerPath = %q, want %q", got, want)
	}
	if got, want := cfg.ShellUDF, filepath.Join(cfg.DataRoot, "shell-udf"); got != want {
		t.Fatalf("ShellUDF = %q, want %q", got, want)
	}
	if got, want := cfg.CodexHome, filepath.Join(userHomeDir(), ".codex"); got != want {
		t.Fatalf("CodexHome = %q, want %q", got, want)
	}
	if got, want := cfg.ClaudeCredentialsPath, filepath.Join(userHomeDir(), ".claude", ".credentials.json"); got != want {
		t.Fatalf("ClaudeCredentialsPath = %q, want %q", got, want)
	}
	if len(cfg.Bindings) != 2 {
		t.Fatalf("len(Bindings) = %d, want 2", len(cfg.Bindings))
	}
	if got, want := cfg.Bindings[0].SelectionOrder, "first"; string(got) != want {
		t.Fatalf("Bindings[0].SelectionOrder = %q, want %q", got, want)
	}
	if got, want := cfg.Bindings[1].SelectionOrder, "fast-follow"; string(got) != want {
		t.Fatalf("Bindings[1].SelectionOrder = %q, want %q", got, want)
	}
}

func TestWithDataRootRederivesUnsetPathsAndPreservesExplicitPaths(t *testing.T) {
	cfg := Defaults()
	got := cfg.WithDataRoot(filepath.Join(t.TempDir(), "clean"))

	if got.DataRoot == cfg.DataRoot {
		t.Fatalf("DataRoot did not change: %q", got.DataRoot)
	}
	if want := filepath.Join(got.DataRoot, "ledger", "gormlin-ledger.db"); got.LedgerPath != want {
		t.Fatalf("LedgerPath = %q, want %q", got.LedgerPath, want)
	}
	if want := filepath.Join(got.DataRoot, "shell-udf"); got.ShellUDF != want {
		t.Fatalf("ShellUDF = %q, want %q", got.ShellUDF, want)
	}

	cfg.LedgerPath = filepath.Join(t.TempDir(), "custom-ledger.db")
	cfg.ShellUDF = filepath.Join(t.TempDir(), "custom-udf")
	got = cfg.WithDataRoot(filepath.Join(t.TempDir(), "another-clean"))
	if got.LedgerPath != cfg.LedgerPath {
		t.Fatalf("explicit LedgerPath = %q, want %q", got.LedgerPath, cfg.LedgerPath)
	}
	if got.ShellUDF != cfg.ShellUDF {
		t.Fatalf("explicit ShellUDF = %q, want %q", got.ShellUDF, cfg.ShellUDF)
	}
}

func TestValidateNamesInvalidField(t *testing.T) {
	validRoot := t.TempDir()
	validHome := t.TempDir()
	tests := []struct {
		name  string
		cfg   Config
		field string
	}{
		{
			name:  "empty data root",
			cfg:   Config{},
			field: "DataRoot",
		},
		{
			name: "relative ledger path",
			cfg: Config{
				DataRoot:              validRoot,
				LedgerPath:            "ledger.db",
				ShellUDF:              filepath.Join(validRoot, "shell-udf"),
				CodexHome:             filepath.Join(validHome, ".codex"),
				ClaudeCredentialsPath: filepath.Join(validHome, ".claude", ".credentials.json"),
			},
			field: "LedgerPath",
		},
		{
			name: "empty debug module",
			cfg: Config{
				DataRoot:              validRoot,
				LedgerPath:            filepath.Join(validRoot, "ledger", "gormlin-ledger.db"),
				ShellUDF:              filepath.Join(validRoot, "shell-udf"),
				CodexHome:             filepath.Join(validHome, ".codex"),
				ClaudeCredentialsPath: filepath.Join(validHome, ".claude", ".credentials.json"),
				DebugModules:          []string{"browser", ""},
			},
			field: "DebugModules[1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fieldErr *FieldError
			if err := tt.cfg.Validate(); !errors.As(err, &fieldErr) {
				t.Fatalf("Validate() error = %v, want *FieldError", err)
			} else if fieldErr.Field != tt.field {
				t.Fatalf("FieldError.Field = %q, want %q", fieldErr.Field, tt.field)
			}
		})
	}
}
