package config

// palace_tool_face.go — one Palace tool face's stored value: its ruled default,
// its own-field checks and its change detection.
//
// W-native; no quarry provenance. The quarry's MCP server bound a fixed port from
// a hardcoded setup path with no configuration field, no reported address and no
// rebind; nothing is lifted.
//
// Authority. The shape is the prime's phase-2a ruling of 2026-09-21 21:40:
// `{enabled: false, label: "local", listen: "127.0.0.1:0", families: [],
// hook_enabled: false}`. The ID and Access fields, and the list they belong to,
// arrived with docs/contracts/palace-face-access.md section 3. The list itself
// lives in palace_tool_faces.go; this file owns one face's value.
//
// Startup precedence is composition (cmd/gormlin/toolface.go). Binding, mounting
// and the effective-address receipt are internal/toolface's.

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The default face: disabled, on an ephemeral loopback port, serving no family
// and no hook. Exactly the prime's ruled shape, with the stable ID the contract
// adds. A disabled default is the only safe one: a face is a local HTTP/MCP
// listener that dispatches Palace tool calls, so it comes up because an operator
// asked, never because a config file was silent.
const (
	defaultPalaceToolFaceID          = "local"
	defaultPalaceToolFaceEnabled     = false
	defaultPalaceToolFaceLabel       = "local"
	defaultPalaceToolFaceListen      = "127.0.0.1:0"
	defaultPalaceToolFaceHookEnabled = false
)

// DefaultPalaceToolFace returns the ruled default face. Families is an empty
// non-nil slice so a stored default and an operator-cleared selection are the
// same value: "serves no family", which with hook_enabled false is a face that
// does nothing and is disabled anyway.
func DefaultPalaceToolFace() seam.FaceConfig {
	return seam.FaceConfig{
		ID:          defaultPalaceToolFaceID,
		Enabled:     defaultPalaceToolFaceEnabled,
		Label:       defaultPalaceToolFaceLabel,
		Listen:      defaultPalaceToolFaceListen,
		Families:    []string{},
		HookEnabled: defaultPalaceToolFaceHookEnabled,
	}
}

// DefaultPalaceToolFaces is the default list: the one ruled default face. A
// fresh install therefore stores exactly what it stored before the list existed.
func DefaultPalaceToolFaces() []seam.FaceConfig {
	return []seam.FaceConfig{DefaultPalaceToolFace()}
}

// palaceToolFaceMaxFamilies bounds the stored list. It is not the registry — the
// registered family NAMES are internal/toolface's (KnownFamilies) and are checked
// where the face mounts, because a configuration authority that hardcoded the
// list would be a second definition of it. This bound exists so a malformed
// durable row cannot make every reader walk an unbounded slice.
const palaceToolFaceMaxFamilies = 32

// palaceToolFaceMaxLabel matches cmd/gormlin/toolface.go's --tool-face-label
// bound, so a label an operator may type at launch is a label they may store.
const palaceToolFaceMaxLabel = 128

// validatePalaceToolFace checks one face's OWN fields: listen address, label and
// families. The ID and the access table are the list's checks (palace_tool_faces.go),
// because they only mean something next to the other faces.
//
// The listen check is the load-bearing one: it is seam.ValidateFaceListen,
// the SAME function the launch flag and internal/toolface's
// bind path call. It runs even when Enabled is false: storing an address that a
// later one-field "enabled: true" edit would bind is the half-checked state this
// refuses to persist.
func validatePalaceToolFace(face seam.FaceConfig) error {
	if err := seam.ValidateFaceBind(face); err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	if face.Enabled && strings.TrimSpace(face.Role) == "" {
		return fmt.Errorf("an enabled face needs a role: the standing agent whose tools it serves")
	}
	if strings.ContainsAny(face.Role, "\r\n\x00") || len(face.Role) > 128 {
		return fmt.Errorf("role must be one standing agent id")
	}
	if strings.ContainsAny(face.Label, "\r\n\x00") || len(face.Label) > palaceToolFaceMaxLabel {
		return fmt.Errorf("label must be one short literal label")
	}
	if len(face.Families) > palaceToolFaceMaxFamilies {
		return fmt.Errorf("families names %d families; at most %d are stored",
			len(face.Families), palaceToolFaceMaxFamilies)
	}
	seen := make(map[string]struct{}, len(face.Families))
	for _, name := range face.Families {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || trimmed != name {
			return fmt.Errorf("families contains a blank or padded family name")
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("families names %q twice", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// clonePalaceToolFace detaches the Families slice and the Access table. Every
// snapshot path goes through it, because a stored configuration value a consumer
// can reorder or rewrite in place is a value two readers can disagree about.
func clonePalaceToolFace(face seam.FaceConfig) seam.FaceConfig {
	face.Families = cloneStrings(face.Families)
	face.Access = face.Access.Clone()
	return face
}

// PalaceToolFaceChanged reports whether two faces differ in any field the face's
// LISTENER acts on. cmd/gormlin uses it to tell a real listener edit from the
// unchanged snapshot the configuration refresh delivers, so an unchanged read
// never costs the operator a rebind.
//
// Access is deliberately NOT in this set. An access-only edit swaps the face's
// policy snapshot without rebinding (docs/contracts/palace-face-access.md section
// 3); PalaceToolFacesChanged is the list-wide diff that includes it.
//
// Families is compared in order as well as by membership: the order is what the
// face reports as its mounted set, and a reordered list is a changed report even
// though it mounts the same families.
func PalaceToolFaceChanged(before, after seam.FaceConfig) bool {
	if before.Enabled != after.Enabled || before.HookEnabled != after.HookEnabled ||
		before.Label != after.Label || before.Listen != after.Listen ||
		before.Role != after.Role || before.AllowRemote != after.AllowRemote ||
		len(before.Families) != len(after.Families) {
		return true
	}
	for i := range before.Families {
		if before.Families[i] != after.Families[i] {
			return true
		}
	}
	return false
}
