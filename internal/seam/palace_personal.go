package seam

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// AgentPersonalDatabaseName is the canonical whole-name default for an agent
// without an explicitly configured database. It does not derive role names or
// read/create a catalog entry. The catalog writer owns first-use creation.
func AgentPersonalDatabaseName(agent OpaqueID) string {
	if agent == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(agent))
	return "agent_" + hex.EncodeToString(digest[:])[:56]
}

// PalacePersonalDatabaseService implements the standing-agent first-use default
// through Palace's catalog writer. The accepted host supplies the agent identity
// and writer context; this is not a model-selectable database routing action.
type PalacePersonalDatabaseService interface {
	EnsurePersonalDatabase(context.Context, OpaqueID) (PalacePersonalDatabase, error)
}

type PalacePersonalDatabase struct {
	// Database is the exact intended whole catalog name, including on an ensure
	// failure. Consumers must never substitute a different default on failure.
	Database string
	Created  bool
}

// PalaceTurnContextService reads automatic context for an accepted conversation.
// It does not dispatch a model, execute a tool, or mutate canonical chat input.
type PalaceTurnContextService interface {
	PreparePalaceTurnContext(context.Context, PalaceTurnContextRequest) (PalaceTurnContext, error)
}

type PalaceTurnContextRequest struct {
	ConversationID  OpaqueID
	StandingAgentID OpaqueID
	ConfigRevision  ConfigRevision
	Database        string
	WorkspaceRoot   string
	Bootstrap       bool
	Prompt          string
	// PersonalDatabaseFailure is an operation-local, closed first-use cause.
	// Read-only estimates leave it empty and never create the database.
	PersonalDatabaseFailure string
	// Estimate marks the context meter's next-request estimate: nothing is
	// sent, so what the context would carry or cut is logged at DEBUG only.
	Estimate bool
	// Previous is the topic of the turn before this one, an extra whiff query
	// (PalacePreviousTurn). Zero on a conversation's first turn, and on an
	// Estimate, which runs no retrieval.
	Previous PalacePreviousTurn
	// ReserveBytes is room the caller appends after Text inside the same
	// bound (the rollover-evidence marker): Text is cut the normal way, by
	// its lowest-priority records, to leave it.
	ReserveBytes int
}

// The automatic context's whole JSON value is bounded at 16 KiB on every turn
// but a session's first (Bootstrap) turn, which carries ~23 KB of session
// orientation before any whiff and so gets 26 KiB (jeff:218, 2026-12-01).
const (
	PalaceTurnContextMaxBytes          = 16 << 10
	PalaceTurnContextBootstrapMaxBytes = 26 << 10
)

// PalaceTurnContextLimit is the bound for one turn's automatic context.
func PalaceTurnContextLimit(bootstrap bool) int {
	if bootstrap {
		return PalaceTurnContextBootstrapMaxBytes
	}
	return PalaceTurnContextMaxBytes
}

type PalaceTurnContext struct {
	// Text is bounded source data with observed provenance.
	Text          string
	BootstrapRead bool
	WhiffCount    int
	// PreviousTurnWhiffCount is how many of WhiffCount are previous-turn
	// whiffs (on an Estimate: the last real turn's, reused for size).
	PreviousTurnWhiffCount int
	OmittedCount           int
	MissingRoleCount       int
	RoutingStatus          string
}
