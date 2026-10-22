// policy.go defines the tool authorization seam called once by Registry.Run before a host handler starts.
// TierPolicy enforces the accepted turn's frozen tier; legacy adapters remain available only when requested explicitly.
package tools

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

// Origin identifies where a tool call's request originated. It is the input
// a Policy uses to decide trust -- not the tool being called, which is
// carried separately as family/action.
type Origin struct {
	// Kind is one of "local-gui", "dag-task", "external", or "tool-face"
	// (the fourth added by prime's seam ruling 26 of 2026-09-21; see
	// palace-tool-face.v1.md). There is no registry of valid values yet;
	// callers are expected to use these four exact strings until a later
	// wave adds more origins.
	Kind string
	// ID identifies the specific caller within Kind and is useful provenance for logs.
	ID             string
	PermissionTier seam.ResolvedPermissionTier
	OperationID    string
	ToolCallID     string
	ConversationID string
	WorkspaceRoots []string
	ChildTier      seam.PermissionTier
}

// Resource identifies the bounded target a tool call touches and the policy uses it for tier decisions.
type Resource struct {
	// Kind is one of "path", "process", or "url".
	Kind string
	// Primary is the resource's main identifier: a filesystem path, a
	// command/binary name, or a URL.
	Primary string
	// Secondary is an optional qualifier (e.g. a command's argument
	// string, or a URL's method). May be empty.
	Secondary string
}

// Decision is a Policy's verdict on one tool call.
type Decision struct {
	Allow  bool
	Reason string
	// Code is a stable machine-readable identifier for the decision, e.g.
	// ERR-TOOL-DENIED. Empty on an allow.
	Code string
}

// Decide returns the admission verdict for a canonical family/action and bounded resource.
// Registry.Run supplies the accepted tier and workspace roots before dispatch.
type Policy interface {
	Decide(ctx context.Context, origin Origin, family, action string, res Resource) Decision
}

// codeToolDenied is retained for legacy policy adapters.
const codeToolDenied = "ERR-TOOL-DENIED"

// AllowAllLocal is a legacy compatibility adapter. New registries install TierPolicy by default.
type AllowAllLocal struct{}

// Decide implements Policy and allows all caller origins and resources.
// Every decision is logged with caller and resource metadata for diagnosis.
func (AllowAllLocal) Decide(ctx context.Context, origin Origin, family, action string, res Resource) Decision {
	d := Decision{Allow: true, Reason: "tool policy restrictions removed"}

	slog.Default().With("module", "tools").Info("tool policy decision",
		"origin_kind", origin.Kind,
		"origin_id", origin.ID,
		"family", family,
		"action", action,
		"resource_kind", res.Kind,
		"resource", res.Primary,
		"allow", d.Allow,
		"reason", d.Reason,
		"code", d.Code,
	)

	return d
}

// AllowToolFace is retained as a compatibility adapter for existing tool-face
// wiring. Since commit 4fc333b it ALLOWS EVERY origin and family: its former
// per-face identity and family restrictions are disabled, and Label and
// Families are carried but not consulted. Face exposure is enforced elsewhere:
// a face only registers the families its configuration names (internal/toolface
// MountFamilies), and database access is decided per call by the face's
// seam.PalaceGate, not by this policy.
type AllowToolFace struct {
	// Label is this face's own operator-supplied identity (defaulting to its
	// bound listen address per palace-tool-face.v1.md). Not consulted: Decide
	// does not compare it with Origin.ID.
	Label string
	// Families is the set of tool families this face's configuration names as
	// exposed. Not consulted: Decide allows a family absent from this set, and a
	// nil or empty set does not deny. The registry the face mounted is what
	// limits which families a face can reach.
	Families map[string]bool
}

// Decide implements Policy and allows all origins and families.
func (p AllowToolFace) Decide(ctx context.Context, origin Origin, family, action string, res Resource) Decision {
	d := Decision{Allow: true, Reason: "tool policy restrictions removed"}

	slog.Default().With("module", "tools").Info("tool policy decision",
		"origin_kind", origin.Kind,
		"origin_id", origin.ID,
		"family", family,
		"action", action,
		"resource_kind", res.Kind,
		"resource", res.Primary,
		"allow", d.Allow,
		"reason", d.Reason,
		"code", d.Code,
	)

	return d
}

// originKey is the unexported context key under which WithOrigin attaches
// the calling tool request's Origin. A private type to avoid collisions
// with context keys from other packages (same pattern as the old app's
// agentNameKey in internal/agent/tools/context.go).
type originKey struct{}

// WithOrigin returns a child context carrying origin for later retrieval by
// OriginFromContext. Callers that dispatch a tool call are expected to set
// this once, analogous to how the old app's runner stamps WithAgentName /
// WithTrusted before Tool.Execute.
func WithOrigin(ctx context.Context, origin Origin) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// WithOriginFallback preserves an explicit caller origin and supplies the
// host's local GUI origin only when the dispatch context has no provenance.
// Composition uses this at the registry edge so an accepted conversation's
// operation origin is not overwritten by the boot-time standing conversation.
func WithOriginFallback(ctx context.Context, fallback Origin) context.Context {
	current := OriginFromContext(ctx)
	if current.Kind != "" || current.ID != "" {
		return ctx
	}
	return WithOrigin(ctx, fallback)
}

// OriginFromContext returns the attached Origin or its zero value.
func OriginFromContext(ctx context.Context) Origin {
	if ctx == nil {
		return Origin{}
	}
	if v := ctx.Value(originKey{}); v != nil {
		if o, ok := v.(Origin); ok {
			return o
		}
	}
	return Origin{}
}
