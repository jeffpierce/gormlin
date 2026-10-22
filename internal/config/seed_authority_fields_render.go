package config

// seed_authority_fields_render.go — how the palace.* authority fields the boot file
// layer carries appear on the boot receipt.
//
// W-native; no quarry provenance. The quarry logged no per-field configuration
// receipt at all.
//
// Named split of internal/config/seed_authority_fields.go at the rendering
// boundary, for CLAUDE.md's 300-line bound. Same audit header as that file.
//
// Each renderer answers one question an operator asks of a boot log: what is this
// field's effective value, in one short line, with nothing in it that must not be
// logged. CLAUDE.md: "Keep only CLI values in help/output, never secrets." None of
// these fields is secret-bearing (config-field-catalog.v1.json records
// never_logged false for FLD-PALACE-TOOL-FACE and all four similarity rows), and
// the one value that is deliberately ABSENT here is each face's effective bound
// address: it is not knowable at seed time and the catalog row says it is
// "reported in diagnostics and Admin, never assumed".

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func renderContextCompaction(policy *seam.ContextCompactionSettings) string {
	if policy == nil {
		return "unset"
	}
	return fmt.Sprintf("reserve=%d margin=%g warn=%g hard=%g", policy.BlorpReserveTokens, policy.WindowMarginFraction, policy.WarnAt, policy.HardAt)
}

// renderPalaceToolFaces renders the stored list, not the running faces. The
// distinction is load-bearing: this line says what the configuration layer
// resolved to, and cmd/gormlin's face receipts say what actually bound. One entry
// per face, in list order, each named by its ID.
func renderPalaceToolFaces(faces []seam.FaceConfig) string {
	if len(faces) == 0 {
		return "none"
	}
	out := make([]string, 0, len(faces))
	for _, face := range faces {
		out = append(out, fmt.Sprintf("%s(enabled=%t label=%q listen=%s families=[%s] hook=%t access=%s)",
			face.ID, face.Enabled, face.Label, face.ListenAddress(),
			strings.Join(face.Families, ","), face.HookEnabled, renderFaceAccess(face.Access)))
	}
	return strings.Join(out, " ")
}

// renderFaceAccess renders one face's access table: its default, then each named
// database in sorted order. Database names are catalog names, not secrets.
func renderFaceAccess(access seam.PalaceFaceAccess) string {
	level := access.Default
	if level == "" {
		level = seam.PalaceAccessRead
	}
	names := make([]string, 0, len(access.Databases))
	for name := range access.Databases {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := []string{"default:" + string(level)}
	for _, name := range names {
		parts = append(parts, name+":"+string(access.Databases[name]))
	}
	return strings.Join(parts, ",")
}

// renderPalaceSimilarity renders the four knobs of ruling 38 in the order the
// catalog rows are declared in.
func renderPalaceSimilarity(policy seam.PalaceSimilarityPolicy) string {
	return fmt.Sprintf("threshold=%g top_k=%d margin=%g require_reciprocal=%t",
		policy.Threshold, policy.TopK, policy.Margin, policy.RequireReciprocal)
}

// renderPalaceProfiles renders one entry per profile as name(standing):databases,
// because ruling 31's boot enumeration reads exactly those three facts and an
// operator debugging a profile miss needs to see the names this install actually
// loaded — the same reason ProfileRegistry.lookup's refusal lists them.
func renderPalaceProfiles(profiles []seam.PalaceProfile) string {
	if len(profiles) == 0 {
		return "none"
	}
	out := make([]string, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, fmt.Sprintf("%s(standing=%t):[%s]",
			profile.Name, profile.Standing, strings.Join(profile.Databases, ",")))
	}
	return strings.Join(out, " ")
}
