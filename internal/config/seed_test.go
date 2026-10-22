package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeedPrecedenceAndUnknownFieldSkip(t *testing.T) {
	tests := []struct {
		name      string
		file      map[string]any
		flags     Flags
		wantField string
		wantFrom  string
		wantValue string
		wantDebug []string
	}{
		{
			name:      "no file keeps non-flag fields at defaults",
			flags:     Flags{DataRoot: "use-temp-root"},
			wantField: "CodexHome",
			wantFrom:  "default",
			wantValue: Defaults().CodexHome,
		},
		{
			name:      "file supplies ledger path",
			file:      map[string]any{"ledger_path": "file-ledger.db"},
			flags:     Flags{DataRoot: "use-temp-root"},
			wantField: "LedgerPath",
			wantFrom:  "file",
			wantValue: "file-ledger.db",
		},
		{
			name:      "flag overrides file debug",
			file:      map[string]any{"debug": "file-module"},
			flags:     Flags{DataRoot: "use-temp-root", Debug: "flag-module", DebugSet: true},
			wantField: "DebugModules",
			wantFrom:  "flag",
			wantValue: "flag-module",
			wantDebug: []string{"flag-module"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.flags.DataRoot == "use-temp-root" {
				tt.flags.DataRoot = root
			}
			if tt.wantField == "LedgerPath" {
				tt.file["ledger_path"] = filepath.Join(root, "file-ledger.db")
				tt.wantValue = filepath.Join(root, "file-ledger.db")
			}
			if tt.file != nil {
				data, err := json.Marshal(tt.file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "gormlin.json"), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			cfg, sources, err := Seed(tt.flags, logger)
			if err != nil {
				t.Fatalf("Seed() error = %v", err)
			}
			got := sourceForField(t, sources, tt.wantField)
			if got.From != tt.wantFrom || got.Value != tt.wantValue {
				t.Fatalf("source %s = %+v, want from=%q value=%q", tt.wantField, got, tt.wantFrom, tt.wantValue)
			}
			if tt.wantDebug != nil && !equalStrings(cfg.DebugModules, tt.wantDebug) {
				t.Fatalf("DebugModules = %v, want %v", cfg.DebugModules, tt.wantDebug)
			}
			if gotLines := strings.Count(logs.String(), "configuration field"); gotLines != len(sources) {
				t.Fatalf("log field lines = %d, want %d; logs=%s", gotLines, len(sources), logs.String())
			}
			for _, source := range sources {
				t.Logf("source field=%s from=%s value=%q", source.Field, source.From, source.Value)
			}
		})
	}

	t.Run("unknown JSON field is skipped", func(t *testing.T) {
		root := t.TempDir()
		data := []byte(`{"not_a_config_field":true}`)
		if err := os.WriteFile(filepath.Join(root, "gormlin.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}

		if _, _, err := Seed(Flags{DataRoot: root}, nil); err != nil {
			t.Fatalf("Seed() error = %v, want tolerant skip", err)
		}
	})
}

func sourceForField(t *testing.T, sources []Source, field string) Source {
	t.Helper()
	for _, source := range sources {
		if source.Field == field {
			return source
		}
	}
	t.Fatalf("source for %s not found in %+v", field, sources)
	return Source{}
}

// equalStrings is shared with this package's other tests; revision_test.go
// declares it.
