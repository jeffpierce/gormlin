// W-native; no quarry provenance.
// reference only: gormlin-app internal/mcp/server/permission_gate.go,
// permission_gate_request.go, face_identity_test.go and bearer_auth.go @
// db473fe6225d9a91db429be4e9971df576db17d7 — read as the record of a defect,
// not lifted as code.
//
// The quarry gated a face through permissions.PermissionManager.Check under a
// PSEUDO-AGENT IDENTITY that defaulted to empty, so two faces that left
// FaceLabel unset shared one identity — and therefore one per-agent policy tier
// and one decision cache. A grant written for one port applied to all of them,
// and one face's cached allow verdict became every face's permanently
// (quarry permission_gate.go's facePermissionIdentity; its own
// face_identity_test.go is the test that pinned the defect's shape).
//
// W's answer, per prime's seam ruling 26 and the project lead's Palace ruling 2: the
// admitting Policy is tools.AllowToolFace, implemented by the tools owner, ONE
// INSTANCE PER FACE, carrying that face's own Label and its own explicit family
// allowlist, and deny for anything unnamed. It is never a widening of
// AllowAllLocal, and nothing in this package constructs a Policy of its own or
// edits internal/tools (ruling 50). This file is the single place that turns a
// face's configuration into that instance.
//
// Caller authentication is honestly absent in v1. The origin allowlist in
// listener.go is a DNS-rebinding defence and nothing else; every local process
// passes it, so this face's caller story is "reached the port". Per the project lead's
// ruling 2 the per-face bearer token is deferred hardening with its shape
// reserved — an optional bearer compared in constant time, checked ahead of
// path routing so it covers the hook endpoint and every future path, empty
// meaning no requirement. It is NOT implemented here, and the reservation is a
// single documented gate point (listener.go's gateRequest), not an unused field
// that would read as a feature.
package toolface

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// NewPolicy returns the Policy instance for one face: its own identity and its
// own exposed families. NOTE: tools.AllowToolFace has allowed every origin and
// family since commit 4fc333b, so this Policy no longer denies anything. What
// limits a face is (1) the registry it mounts, which holds only the families its
// configuration names and that are declared access-aware (access_aware.go), and
// (2) the per-call seam.PalaceGate, which decides database access
// (access_gate.go). The Policy is kept as the seam for a future caller-identity
// check, not as a gate.
//
// families is normally the MOUNTED set rather than the configured set, so a
// family whose backing service is unavailable is not admitted by policy either;
// the caller decides which it passes and reports the difference.
func NewPolicy(face seam.FaceConfig, families []string) tools.Policy {
	allowed := make(map[string]bool, len(families))
	for _, name := range families {
		if name == "" {
			continue
		}
		allowed[name] = true
	}
	return tools.AllowToolFace{Label: face.Identity(), Families: allowed}
}
