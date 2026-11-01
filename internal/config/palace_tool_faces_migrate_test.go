package config

// palace_tool_faces_migrate_test.go — targeted regression support for the
// migration from the retired single `palace_tool_face` object (contract section 3):
// the boot file, the stored revision and the live file edit each take the legacy
// object by the rule palace_tool_faces_migrate.go states.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// legacyFace is the stored single face the running configuration holds today.
func legacyFace() seam.FaceConfig {
	return seam.FaceConfig{Enabled: true, Label: "gormlin-current-palace", Listen: "127.0.0.1:52219",
		Families: []string{"palace_memory", "palace_recall"}, Role: "agent:prime:main"}
}

// faceFileInput builds the watched-file input for a set of raw keys, using the
// same canonical key spelling the live file reader produces.
func faceFileInput(t *testing.T, fields map[string]any) seam.ConfigFileInput {
	t.Helper()
	input := seam.ConfigFileInput{Digest: "test-file-digest"}
	for name, value := range fields {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(raw)
		input.Fields = append(input.Fields, seam.ConfigFileValue{
			Key: canonicalFileKey(name), Value: raw, Hash: hex.EncodeToString(hash[:]),
		})
	}
	return input
}

// hasFileIssue reports whether a file layer skipped field for cause.
func hasFileIssue(issues []fileInputIssue, field, cause string) bool {
	for _, issue := range issues {
		if issue.Field == field && issue.Cause == cause {
			return true
		}
	}
	return false
}

// Migration: the legacy object becomes ONE list entry. Every field is kept and the
// listen address is kept, which is the part an operator's running face depends on.
func TestLegacyPalaceToolFaceMigratesToOneEntryKeepingListen(t *testing.T) {
	root := writeBootFile(t, map[string]any{"palace_tool_face": legacyFace()})
	cfg, _, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.PalaceToolFaces) != 1 {
		t.Fatalf("the legacy object became %d entries, want exactly one: %+v", len(cfg.PalaceToolFaces), cfg.PalaceToolFaces)
	}
	got := cfg.PalaceToolFaces[0]
	if got.ID != "gormlin-current-palace" || got.Label != "gormlin-current-palace" ||
		got.Listen != "127.0.0.1:52219" || !got.Enabled || len(got.Families) != 2 {
		t.Fatalf("migration dropped or changed a field: %+v", got)
	}
}

// The legacy label is the ID only when it is a valid token; otherwise the ID is
// "legacy", so a migrated face always has a usable identity.
func TestLegacyFaceIDFallsBackToLegacyWhenTheLabelIsNotAToken(t *testing.T) {
	face := legacyFace()
	face.Label = "not a token"
	if got := migrateLegacyPalaceToolFace(face).ID; got != "legacy" {
		t.Fatalf("ID = %q for a label that is not a token, want legacy", got)
	}
}

// An explicit empty list means no faces. The legacy object beside it is skipped
// by name and never resurrected.
func TestExplicitEmptyListStaysEmptyAndLegacyIsNotResurrected(t *testing.T) {
	input := faceFileInput(t, map[string]any{
		"palace_tool_faces": []seam.FaceConfig{},
		"palace_tool_face":  legacyFace(),
	})
	got, issues, _, err := applyBootstrapFileInput(Defaults(), &input, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.PalaceToolFaces == nil || len(got.PalaceToolFaces) != 0 {
		t.Fatalf("an explicit empty list became %+v; the legacy object was resurrected", got.PalaceToolFaces)
	}
	if !hasFileIssue(issues, "palace_tool_face", "superseded_by_palace_tool_faces") {
		t.Fatalf("the skipped legacy object was not reported with its cause: %+v", issues)
	}
}

// storedRow builds a stored revision's JSON as a pre-list revision holds it, or as
// a list revision holds it when list is given.
func storedRow(t *testing.T, list json.RawMessage, withLegacy bool) []byte {
	t.Helper()
	raw, err := json.Marshal(Defaults())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "palace_tool_faces")
	if list != nil {
		fields["palace_tool_faces"] = list
	}
	if withLegacy {
		legacy, _ := json.Marshal(legacyFace())
		fields["PalaceToolFace"] = legacy
	}
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// loadStored decodes a stored row the way readRevision does, then migrates it.
func loadStored(row []byte) (Config, string, error) {
	var cfg Config
	if err := json.Unmarshal(row, &cfg); err != nil {
		return cfg, "", err
	}
	id, err := migrateStoredPalaceToolFaces(row, &cfg)
	return cfg, id, err
}

// A stored revision that predates the list migrates its legacy object once, in
// memory. A stored revision that names the list is authoritative, even as an
// empty list, and a null list is absence, not a resurrected face.
func TestStoredRevisionMigratesTheLegacyObjectAndNeverResurrectsIt(t *testing.T) {
	legacyOnly, id, err := loadStored(storedRow(t, nil, true))
	if err != nil || id != "gormlin-current-palace" || len(legacyOnly.PalaceToolFaces) != 1 {
		t.Fatalf("legacy-only revision: id=%q err=%v faces=%+v", id, err, legacyOnly.PalaceToolFaces)
	}

	emptyList, id, err := loadStored(storedRow(t, json.RawMessage(`[]`), true))
	if err != nil || id != "" || emptyList.PalaceToolFaces == nil || len(emptyList.PalaceToolFaces) != 0 {
		t.Fatalf("explicit empty list was resurrected: id=%q err=%v faces=%+v", id, err, emptyList.PalaceToolFaces)
	}

	nullList, id, err := loadStored(storedRow(t, json.RawMessage(`null`), true))
	if err != nil || id != "" || len(nullList.PalaceToolFaces) != 0 {
		t.Fatalf("a null list resurrected the legacy object: id=%q err=%v faces=%+v", id, err, nullList.PalaceToolFaces)
	}
}

// A live file edit of the legacy key is ignored once a list is stored: the default
// list counts as stored on a running authority.
func TestLiveLegacyKeyIsSkippedOnceAListIsStored(t *testing.T) {
	input := faceFileInput(t, map[string]any{"palace_tool_face": legacyFace()})
	base := Defaults()
	got, issues, _, err := applyBootstrapFileInput(base, &input, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasFileIssue(issues, "palace_tool_face", "palace_tool_faces_already_stored") {
		t.Fatalf("the live legacy edit was not skipped with its cause: %+v", issues)
	}
	if PalaceToolFacesChanged(base.PalaceToolFaces, got.PalaceToolFaces) {
		t.Fatalf("the stored list changed: %+v", got.PalaceToolFaces)
	}
}

// A patch still carrying the retired single face is refused by name.
func TestLegacySinglePatchIsRefusedByName(t *testing.T) {
	face := legacyFace()
	_, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "test",
		Patch: seam.ConfigPatch{PalaceToolFace: &face}})
	if err == nil || !strings.Contains(err.Error(), "palace_tool_faces") {
		t.Fatalf("the retired single-face patch was not refused by name: %v", err)
	}
}

// A boot file naming the LIST seeds the list: two faces, each with its own ID, its
// own listener and its own access table, all kept as the file wrote them.
func TestBootFileListSeedsTheList(t *testing.T) {
	root := writeBootFile(t, map[string]any{"palace_tool_faces": []map[string]any{
		{"id": "codex", "enabled": true, "label": "codex", "role": "agent:prime:main", "listen": "127.0.0.1:52219",
			"families": []string{"palace_memory"}, "access": map[string]any{
				"default": "read", "databases": map[string]string{"gormlin": "write"}}},
		{"id": "prime", "enabled": false, "label": "prime", "listen": "127.0.0.1:52220",
			"families": []string{"palace_memory"}},
	}})
	cfg, _, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("a boot file naming the list failed the seed: %v", err)
	}
	if len(cfg.PalaceToolFaces) != 2 || cfg.PalaceToolFaces[0].ID != "codex" || cfg.PalaceToolFaces[1].ID != "prime" {
		t.Fatalf("the boot file's list did not seed in order: %+v", cfg.PalaceToolFaces)
	}
	if got := cfg.PalaceToolFaces[0].Access.Level("gormlin"); got != seam.PalaceAccessWrite {
		t.Fatalf("the seeded access table lost its database level: %q", got)
	}
}
