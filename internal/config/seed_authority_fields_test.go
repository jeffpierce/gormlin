package config

// seed_authority_fields_test.go — ruling 71's regression. It protects a
// demonstrated expensive failure: a `gormlin.json` merely NAMING
// `palace_tool_face` failed the ENTIRE boot at stage=config-seed, which
// docs/claude-code-palace-2f-result-2026-09-22.md's "Boot 2" reproduced and which
// cost that round its whole witness stage (`pkg.green=false`, 0 of 10 contracts
// witnessed).
//
// The first test is the ruling's own sentence turned into an assertion: one file
// naming EVERY authority field the seed accepts boots without error. It is written
// as one file rather than one per key deliberately — the defect was that the
// PRESENCE of an unnamed key rejected the whole file, so a per-key test would pass
// against a seed that still refused the combination.

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// authorityBootFile is every key applyAuthorityFileFields owns plus one
// pre-existing key, so the file exercises both halves of seed.go's decode table in
// one pass.
//
// `providers` is named as an explicit null and `provider_origin` as an empty
// string: those two are paired by Config.validateBase's own invariant
// (ProviderOrigin is only valid alongside a non-nil Providers), and populating
// them is the provider ENROLLMENT path's output, not a hand-authored boot value.
// What ruling 71 requires of them is that naming the key does not kill the boot,
// which is exactly what these two values assert.
func authorityBootFile() map[string]any {
	window := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	return map[string]any{
		"logging_level":     "debug",
		"palace_tool_face":  map[string]any{"enabled": true, "label": "seeded", "role": "agent:prime:main", "listen": "127.0.0.1:0", "families": []string{"palace_memory"}, "hook_enabled": true},
		"palace_similarity": map[string]any{"threshold": 0.8, "top_k": 5, "margin": 0.02, "require_reciprocal": true},
		"palace_profiles": []map[string]any{
			{"name": "rpg", "databases": []string{"rpg_project", "rpg_sessions"}, "standing": true},
			{"name": "solo", "databases": []string{}, "standing": false},
		},
		"request_limits": []map[string]any{{
			"policy_id": "p1", "enabled": true, "request_limit": 100,
			"window_start": window.Format(time.RFC3339Nano),
			"window_end":   window.Add(24 * time.Hour).Format(time.RFC3339Nano),
		}},
		"provider_origin":          "",
		"providers":                nil,
		"standing_agent_revisions": map[string]uint64{"prime": 3},
		"billing_sources": []map[string]any{{
			"id": "openai-main", "label": "OpenAI main", "vendor_id": "VENDOR-OPENAI",
			"enabled": false, "credential_environment": "OPENAI_BILLING_KEY", "organization_id": "org-123",
			"project_ids": []string{"proj-1"}, "api_key_ids": []string{"key-1"},
		}},
	}
}

func writeBootFile(t *testing.T, contents map[string]any) string {
	t.Helper()
	root := t.TempDir()
	raw, err := json.Marshal(contents)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// RULING 71: a boot file naming a real field never fails the boot. Every value is
// then asserted to have actually LANDED, because "accepted the key and dropped the
// value" would pass a boots-without-error check while being a silent ignore.
func TestSeedAcceptsEveryAuthorityFieldItOwns(t *testing.T) {
	root := writeBootFile(t, authorityBootFile())
	cfg, sources, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("a boot file naming the authority's own fields failed the seed: %v", err)
	}

	// The legacy palace_tool_face object is migrated to the ONE list entry, keeping
	// its fields and taking its label as the ID.
	if len(cfg.PalaceToolFaces) != 1 || cfg.PalaceToolFaces[0].ID != "seeded" ||
		!cfg.PalaceToolFaces[0].Enabled || cfg.PalaceToolFaces[0].Label != "seeded" ||
		len(cfg.PalaceToolFaces[0].Families) != 1 || cfg.PalaceToolFaces[0].Families[0] != "palace_memory" ||
		!cfg.PalaceToolFaces[0].HookEnabled {
		t.Errorf("palace_tool_face did not land as one list entry: %+v", cfg.PalaceToolFaces)
	}
	if cfg.PalaceSimilarity != (seam.PalaceSimilarityPolicy{Threshold: 0.8, TopK: 5, Margin: 0.02, RequireReciprocal: true}) {
		t.Errorf("palace_similarity did not land: %+v", cfg.PalaceSimilarity)
	}
	if len(cfg.PalaceProfiles) != 2 || cfg.PalaceProfiles[0].Name != "rpg" ||
		!cfg.PalaceProfiles[0].Standing || len(cfg.PalaceProfiles[0].Databases) != 2 ||
		cfg.PalaceProfiles[1].Name != "solo" || cfg.PalaceProfiles[1].Standing {
		t.Errorf("palace_profiles did not land: %+v", cfg.PalaceProfiles)
	}
	if len(cfg.RequestLimits) != 1 || cfg.RequestLimits[0].PolicyID != "p1" ||
		cfg.RequestLimits[0].RequestLimit != 100 {
		t.Errorf("request_limits did not land: %+v", cfg.RequestLimits)
	}
	if cfg.StandingAgentRevisions["prime"] != 3 {
		t.Errorf("standing_agent_revisions did not land: %+v", cfg.StandingAgentRevisions)
	}
	if len(cfg.BillingSources) != 1 || cfg.BillingSources[0].ID != "openai-main" ||
		cfg.BillingSources[0].CredentialEnvironment != "OPENAI_BILLING_KEY" || len(cfg.BillingSources[0].ProjectIDs) != 1 {
		t.Errorf("billing_sources did not land: %+v", cfg.BillingSources)
	}

	// The boot receipt names the LAYER each of the three palace fields came from, so
	// an operator reading the log can tell a seeded selection from a default without
	// reading source. That is the other half of the field being real.
	from := map[string]string{}
	value := map[string]string{}
	for _, source := range sources {
		from[source.Field], value[source.Field] = source.From, source.Value
	}
	for _, field := range []string{"PalaceToolFaces", "PalaceSimilarity", "PalaceProfiles", "BillingSources"} {
		if from[field] != "file" {
			t.Errorf("%s reported source %q, want file", field, from[field])
		}
		if value[field] == "" {
			t.Errorf("%s reported no value on the boot receipt", field)
		}
	}
}

// Unknown fields are skipped without refusing valid siblings or boot.
func TestSeedSkipsAKeyThatIsNotAField(t *testing.T) {
	root := writeBootFile(t, map[string]any{"palace_tool_faces": map[string]any{"enabled": true}})
	if _, _, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("an unknown key prevented boot: %v", err)
	}
}

// Invalid file values are skipped per key while the defaults remain usable.
func TestSeedSkipsInvalidAuthorityFieldByName(t *testing.T) {
	for _, row := range []struct {
		name  string
		file  map[string]any
		field string
	}{
		{"threshold out of range", map[string]any{"palace_similarity": map[string]any{"threshold": 1.5}}, "palace_similarity"},
		{"duplicate profile name", map[string]any{"palace_profiles": []map[string]any{{"name": "a"}, {"name": "a"}}}, "palace_profiles"},
		{"request limit without a policy id", map[string]any{"request_limits": []map[string]any{{"request_limit": 1}}}, "request_limits"},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := writeBootFile(t, row.file)
			cfg, _, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("invalid %s prevented boot: %v", row.field, err)
			}
			if row.field == "palace_similarity" && cfg.PalaceSimilarity != DefaultPalaceSimilarity() {
				t.Fatalf("invalid similarity was applied: %+v", cfg.PalaceSimilarity)
			}
		})
	}
}

// An ABSENT palace field takes the ruled default, which is what makes the seeded
// case above an observation of the file rather than of the defaults.
func TestSeedDefaultsThePalaceFieldsWhenTheFileOmitsThem(t *testing.T) {
	root := writeBootFile(t, map[string]any{"logging_level": "warn"})
	cfg, _, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if PalaceToolFacesChanged(cfg.PalaceToolFaces, DefaultPalaceToolFaces()) {
		t.Errorf("an omitted palace_tool_faces = %+v, want the ruled default %+v",
			cfg.PalaceToolFaces, DefaultPalaceToolFaces())
	}
	if cfg.PalaceSimilarity != DefaultPalaceSimilarity() {
		t.Errorf("an omitted palace_similarity = %+v, want the ruled default %+v",
			cfg.PalaceSimilarity, DefaultPalaceSimilarity())
	}
	if len(cfg.PalaceProfiles) != 0 {
		t.Errorf("an omitted palace_profiles came up with %d profiles", len(cfg.PalaceProfiles))
	}
}
