package config

// palace_tool_faces.go — the `palace_tool_faces` list: its validation, its deep
// copy, its diff and its whole-list apply.
//
// Authority: docs/contracts/palace-face-access.md section 3. The list is one
// authoritative value. A face is identified by its ID, which is separate from its
// label and its listen address. The apply is a whole-list swap: the faces are
// bound from the list as a unit, and a per-face patch would mean an intermediate
// set of faces nobody asked for.

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// palaceToolFaceMaxID bounds a face ID: a token, not a sentence.
const palaceToolFaceMaxID = 64

// palaceBackupFamily is the family name internal/tools/palacebackup declares as
// FamilyName. Config cannot import that package, so the spelling is held here
// once and the backup-on-none rule reads it through this constant.
const palaceBackupFamily = "palace_backup"

// palaceToolFaceLegacyPatchCause is the refusal for a patch that still carries
// the retired single face. The whole list is the only door.
const palaceToolFaceLegacyPatchCause = "palace_tool_face was replaced by palace_tool_faces: send the whole list in palace_tool_faces"

// validFaceIDToken reports whether id is a stable token: letters, digits, '.', '_'
// or '-', starting with a letter or digit, at most palaceToolFaceMaxID bytes.
func validFaceIDToken(id string) bool {
	if id == "" || len(id) > palaceToolFaceMaxID {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case (c == '.' || c == '_' || c == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// validatePalaceToolFaceID refuses a blank, padded or non-token ID. A blank ID
// cannot name itself, so it is named by its position in the list.
func validatePalaceToolFaceID(id string, index int) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("palace_tool_faces[%d] has a blank id; every face needs a stable id", index)
	}
	if strings.TrimSpace(id) != id {
		return fmt.Errorf("face id %q is padded with spaces; an id is an exact token", id)
	}
	if !validFaceIDToken(id) {
		return fmt.Errorf("face id %q is not a token: use letters, digits, '.', '_' or '-', starting with a letter or digit, at most %d bytes",
			id, palaceToolFaceMaxID)
	}
	return nil
}

// listenOwnerKey returns the normalized listen address a face binds and whether
// that address can conflict. Port 0 is ephemeral: the OS hands each such face a
// different port, so it never conflicts and is never a key.
func listenOwnerKey(face seam.FaceConfig) (string, bool) {
	address := strings.TrimSpace(face.ListenAddress())
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", false // already refused by validatePalaceToolFace
	}
	if n, convErr := strconv.Atoi(port); convErr == nil && n == 0 {
		return "", false
	}
	return address, true
}

// faceHasFamily reports whether families names name exactly.
func faceHasFamily(families []string, name string) bool {
	for _, family := range families {
		if family == name {
			return true
		}
	}
	return false
}

// validatePalaceToolFaces admits or refuses one stored or edited list. Every
// refusal names the face it is about, so an operator reading the receipt or the
// boot log knows which face to fix.
func validatePalaceToolFaces(faces []seam.FaceConfig) error {
	ids := make(map[string]struct{}, len(faces))
	owners := make(map[string]string, len(faces))
	for i, face := range faces {
		if err := validatePalaceToolFaceID(face.ID, i); err != nil {
			return err
		}
		if _, duplicate := ids[face.ID]; duplicate {
			return fmt.Errorf("palace_tool_faces names face id %q twice", face.ID)
		}
		ids[face.ID] = struct{}{}
		if err := validatePalaceToolFace(face); err != nil {
			return fmt.Errorf("face %q: %w", face.ID, err)
		}
		if err := face.Access.Validate(); err != nil {
			return fmt.Errorf("face %q: %w", face.ID, err)
		}
		if face.HookEnabled && face.Access.HasNone() {
			return fmt.Errorf("face %q: hook_enabled needs every database readable, but a database resolves to none", face.ID)
		}
		if faceHasFamily(face.Families, palaceBackupFamily) && face.Access.HasNone() {
			return fmt.Errorf("face %q: palace_backup copies the whole catalog file, so every database must be readable, but a database resolves to none", face.ID)
		}
		if address, shared := listenOwnerKey(face); shared {
			if owner, taken := owners[address]; taken {
				return fmt.Errorf("faces %q and %q both listen on %s; each face needs its own address", owner, face.ID, address)
			}
			owners[address] = face.ID
		}
	}
	return nil
}

// ClonePalaceToolFaces deep-copies a list: each face's Families slice and its
// Access table. A nil list stays nil (no list stored) and an empty list stays
// empty (an explicit "no faces"), because the two are different stored states.
func ClonePalaceToolFaces(faces []seam.FaceConfig) []seam.FaceConfig {
	if faces == nil {
		return nil
	}
	out := make([]seam.FaceConfig, len(faces))
	for i := range faces {
		out[i] = clonePalaceToolFace(faces[i])
	}
	return out
}

// applyPalaceToolFacesPatch is the whole apply: validate the complete list, then
// swap it in as a deep copy. There is no per-face merge on purpose: the patch
// carries the complete list (seam.ConfigPatch.PalaceToolFaces), and "remove this
// face" must be expressible.
func applyPalaceToolFacesPatch(c Config, faces []seam.FaceConfig) (Config, error) {
	if faces == nil {
		faces = []seam.FaceConfig{}
	}
	if err := validatePalaceToolFaces(faces); err != nil {
		return Config{}, invalidPolicy(err.Error())
	}
	c.PalaceToolFaces = ClonePalaceToolFaces(faces)
	return c, nil
}

// findPalaceToolFace returns the face with id from faces, and whether it was there.
func findPalaceToolFace(faces []seam.FaceConfig, id string) (seam.FaceConfig, bool) {
	for _, face := range faces {
		if face.ID == id {
			return face, true
		}
	}
	return seam.FaceConfig{}, false
}

// palaceFaceAccessEqual compares two access tables by their resolved meaning: an
// omitted default and an explicit "read" are the same access.
func palaceFaceAccessEqual(a, b seam.PalaceFaceAccess) bool {
	if accessDefaultLevel(a) != accessDefaultLevel(b) || len(a.Databases) != len(b.Databases) {
		return false
	}
	for name, level := range a.Databases {
		if other, ok := b.Databases[name]; !ok || other != level {
			return false
		}
	}
	return true
}

// accessDefaultLevel resolves an omitted default to read, as Level does.
func accessDefaultLevel(a seam.PalaceFaceAccess) seam.PalaceAccessLevel {
	if a.Default == "" {
		return seam.PalaceAccessRead
	}
	return a.Default
}

// PalaceToolFacesChanged is the list-wide diff: any change in the list's length,
// order, IDs, listener fields or access. It is the signal that a list was edited
// at all. Per-face listener decisions use PalaceToolFaceChanged on the matched ID,
// so an access-only change does not rebind a listener.
func PalaceToolFacesChanged(before, after []seam.FaceConfig) bool {
	if len(before) != len(after) {
		return true
	}
	for i := range before {
		b, a := before[i], after[i]
		if b.ID != a.ID || PalaceToolFaceChanged(b, a) || !palaceFaceAccessEqual(b.Access, a.Access) {
			return true
		}
	}
	return false
}
