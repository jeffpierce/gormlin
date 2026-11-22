// Gormlin-native; nothing ported.
// reference only: the earlier implementation's permission gate, face identity
// and bearer auth — read as the record of a defect, not lifted as code.
//
// The earlier implementation gated a face through permissions.PermissionManager.Check under a
// PSEUDO-AGENT IDENTITY that defaulted to empty, so two faces that left
// FaceLabel unset shared one identity — and therefore one per-agent policy tier
// and one decision cache. A grant written for one port applied to all of them,
// and one face's cached allow verdict became every face's permanently
// (its facePermissionIdentity; its own face identity
// test pinned the defect's shape).
//
// Gormlin's answer: the
// admitting Policy is tools.AllowToolFace, implemented by the tools owner, ONE
// INSTANCE PER FACE, carrying that face's own Label and its own family set.
// Since commit 4fc333b it carries them without consulting them: it allows every
// origin and family and denies nothing (see NewPolicy for what does limit a
// face). It is never a widening of AllowAllLocal, and nothing in this package constructs a Policy of its own or
// edits internal/tools. This file is the single place that turns a
// face's configuration into that instance.
//
// Caller authentication is honestly absent in v1. The origin allowlist in
// listener.go is a DNS-rebinding defence and nothing else; every local process
// passes it, so this face's caller story is "reached the port". The
// per-face bearer token is deferred hardening with its shape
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
