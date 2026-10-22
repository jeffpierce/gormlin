package config

// palace_tool_faces_migrate.go — the migration from the retired single
// `palace_tool_face` object to the `palace_tool_faces` list.
//
// Rules (docs/contracts/palace-face-access.md section 3):
//   - The legacy object becomes the ONE list entry: every field kept, its listen
//     address kept.
//   - Its ID is its label when the label is a valid token, otherwise "legacy".
//   - Once a list exists, even an explicit empty one, the legacy object is never
//     resurrected. A stored revision that names the list key is authoritative.
//   - Writes go forward as the list only; nothing writes the legacy key again.
//
// Three readers take the legacy object, and each one logs where it decides:
//   - a stored revision (durable.go readRevisionMigrating), logged once at boot;
//   - a boot file on first seed (seed.go, noteLegacyFaceSeed);
//   - a boot-file or live-watched edit of the legacy key (file_overlay.go), whose
//     skip cause is legacyFaceSkipCause.

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Canonical file key names, as seed_file_input.go's canonicalFileKey spells them.
const (
	canonicalFaceListKey   = "palaceToolFaces"
	canonicalLegacyFaceKey = "palaceToolFace"
)

// Stored JSON key names: Config's json tags. A stored revision written before the
// list carries storedLegacyFaceKey and no storedFaceListKey.
const (
	storedFaceListKey   = "palace_tool_faces"
	storedLegacyFaceKey = "PalaceToolFace"
)

// legacyFaceFallbackID is the ID a legacy object takes when its label is not a
// valid token.
const legacyFaceFallbackID = "legacy"

// legacyFaceID returns the ID a migrated legacy face takes.
func legacyFaceID(label string) string {
	if validFaceIDToken(label) {
		return label
	}
	return legacyFaceFallbackID
}

// migrateLegacyPalaceToolFace turns the single retired object into one list
// entry. Every field is kept. An ID the object already carries is honored; if it
// carries none, the ID is the label or "legacy".
func migrateLegacyPalaceToolFace(face seam.FaceConfig) seam.FaceConfig {
	out := clonePalaceToolFace(face)
	if out.ID == "" {
		out.ID = legacyFaceID(face.Label)
	}
	return out
}

// legacyFaceSkipCause says why a legacy `palace_tool_face` key in a boot file is
// skipped, or "" when it may apply. listNamed is whether the same file names the
// list key. firstSeed is whether this is the first seed of a fresh base (the only
// caller passing allowLocations=true, seed.go): later, the base is stored state
// and the list already exists.
func legacyFaceSkipCause(listNamed, firstSeed bool) string {
	switch {
	case listNamed:
		return "superseded_by_palace_tool_faces"
	case !firstSeed:
		return "palace_tool_faces_already_stored"
	}
	return ""
}

// migrateStoredPalaceToolFaces applies the migration to one stored revision's
// JSON. It returns the ID the legacy object became, or "" when nothing migrated.
func migrateStoredPalaceToolFaces(raw []byte, c *Config) (string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", err
	}
	if _, named := fields[storedFaceListKey]; named {
		return "", nil
	}
	legacyRaw, present := fields[storedLegacyFaceKey]
	if !present || string(legacyRaw) == "null" {
		return "", nil
	}
	var legacy seam.FaceConfig
	if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
		return "", fmt.Errorf("stored %s: %w", storedLegacyFaceKey, err)
	}
	face := migrateLegacyPalaceToolFace(legacy)
	c.PalaceToolFaces = []seam.FaceConfig{face}
	return face.ID, nil
}

// noteLegacyFaceSeed logs one line when a boot file's legacy object became the
// one list entry on first seed. The condition is the exact one the apply took:
// the file named no list, and the per-key overlay recorded the list as applied
// from the file. A skipped legacy key is logged by the seed's skipped-key loop.
func noteLegacyFaceSeed(log *slog.Logger, file fileConfig, applied map[string]string) {
	if file.PalaceToolFaces != nil || file.PalaceToolFace == nil || applied["PalaceToolFaces"] != "file" {
		return
	}
	migrated := migrateLegacyPalaceToolFace(*file.PalaceToolFace)
	log.Info("bootstrap palace_tool_face became the one palace_tool_faces entry", "module", "config",
		"receipt", true, "face_id", migrated.ID, "listen", migrated.ListenAddress(),
		"cause", "boot file names the retired palace_tool_face object and no palace_tool_faces list")
}
