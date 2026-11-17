// Gormlin-native; nothing ported.
// reference only: the earlier implementation's server — its Options fields are the
// reference for the ones kept here (Name, Version, Instructions,
// MaxResultChars, SpillDir, Hook, FaceLabel); its Tool map, registration
// order, dynamic tool source, permissions.PermissionManager, VisibleBrowser,
// OriginScopedSubjects and BearerToken are all not carried in v1, so this file
// is Gormlin's own construction rather than a port of that one.
//
// face_server.go holds one face's construction: what it was configured to be
// (Options), what it is (Server), and the two module names its records carry.
// The transport itself is listener.go; the lifecycle is runtime.go.
package toolface

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// DefaultMaxResultChars is the serve-time budget for a single tool result's
// text content, carried from the earlier implementation: Claude Code warns at 10k tokens of
// MCP output and hard-caps at 25k, so 80k chars stays under the hard cap with
// room for the rest of the turn. Over-budget results are clamped with an
// explanatory note (result.go), never errored. Each Gormlin family already bounds
// its own result, so this clamp is a second bound, never the first.
const DefaultMaxResultChars = 80_000

// MaxToolsBodyBytes bounds a POST body on a tools path. It is the memory
// operator's own raw allowance for its mutate schema, REFERENCED and not
// copied: a per-path bound cannot be chosen before
// the body is decoded, so the transport admits what the widest decoded owner
// admits and every owner's decoded bounds still apply independently
// afterwards. The hook path has its own, much smaller bound
// (HookBodyBoundBytes, hook.go).
const MaxToolsBodyBytes = int64(seam.PalaceMemoryMaxJSONBytes)

// Options configures a Server. Zero values are usable: an empty Options
// serves an empty tool set and denies every call, which is the correct
// posture for a face whose configuration named no family.
type Options struct {
	// Name and Version are the server identity the MCP server reports:
	// serverInfo in initialize, and the serverInfo _meta of every
	// current-revision result.
	Name    string
	Version string

	// Instructions is optional server-level guidance returned from
	// initialize and server/discover; clients may surface it to their model.
	Instructions string

	// Label is this face's own identity (seam.FaceConfig.Identity()). It is
	// stamped as tools.Origin.ID on every dispatch, named in every policy
	// denial, and logged on every record. Empty falls back to the constant
	// below only so a test server is legible; production wiring always
	// supplies one, because two faces sharing an identity is the earlier
	// implementation's defect this field exists to prevent.
	Label string

	// FaceID is the face's stable id (seam.FaceConfig.ID). It names the face in
	// every access refusal and receipt and is the writer stamp's face principal
	// (seam.FacePrincipal). Empty means the stamp carries no principal rather
	// than a guessed one; production wiring always supplies it.
	FaceID string

	// Access is the face's database access table at construction; the zero
	// value means default read. A live access-only edit replaces it with
	// SetAccess, with no rebind. ConfigRevision is the revision it came from.
	Access         seam.PalaceFaceAccess
	ConfigRevision uint64
	// ReadPermissionTier reads the live operator mode for every call. Nil is a
	// closed refusal, never an implicit full tier.
	ReadPermissionTier PermissionTierReader

	// Registry is the served set at construction: Gormlin's tools-contract
	// registry, already name-sorted by Definitions(). The face serves it
	// verbatim and assembles no second set. Nil serves no tools. A families
	// edit replaces it, with Policy and Families, through SetFamilies; nothing
	// reads these three fields after New.
	Registry *tools.Registry

	// Policy gates every tools/call. Nil is NOT "no gate": New installs a
	// deny-everything policy, because a face that reaches Palace writes must
	// not go wide open because bring-up forgot to wire one.
	Policy tools.Policy

	// Families is this face's configured, mounted family list, reported in
	// its records so the operator knows which stanza to edit. The enforcing
	// copy lives in the Policy; this one is for the message.
	Families []string

	// MaxResultChars caps a single tool result's text content. Zero means
	// DefaultMaxResultChars.
	MaxResultChars int

	// SpillDir, when non-empty, receives the FULL text of any result that
	// exceeds MaxResultChars; the truncation note then carries the path.
	// Empty disables spilling: over-budget results are clamped with advice.
	SpillDir string

	// Hook, when non-nil, is mounted at POST /hook — the hook leaf's
	// *HookHandler in production. Nil serves no hook path, and enabling the
	// hook enables no family.
	Hook http.Handler

	// Role is the standing agent whose role this face serves, and RoleTools
	// resolves that role's admitted tools against Registry on every list and
	// call (so an edit by Prime takes effect at once). RoleTools nil serves
	// the whole Registry; the Runtime, which is the production constructor,
	// never builds a face without both.
	Role      string
	RoleTools RoleToolsFunc
	// RoleRevision, when non-nil, is the cheap read the role watch makes when
	// RoleChanges is raised while a client listens for list changes; the role
	// itself is read only when the token moves (face_mcp_watch.go).
	RoleRevision RoleRevisionFunc
	// RoleChanges, when non-nil, is what wakes that watch: raised after each
	// write to the store the role is read from. Nil leaves a role edit to reach
	// a listening client on its next list or call.
	RoleChanges RoleChangesFunc
	// Permissions, when non-nil, puts the toolperm authority on every call:
	// Deny refuses, Ask raises the card in Role's main conversation.
	Permissions *FacePermissions
	// AllowRemote lets Start bind a non-loopback address (FaceConfig.AllowRemote).
	AllowRemote bool

	// MaxBodyBytes overrides MaxToolsBodyBytes for the tools path. Zero
	// means the referenced memory-operator allowance.
	MaxBodyBytes int64

	// Log receives this face's records under module palace.toolface.mcp.
	// Nil uses slog.Default().
	Log *slog.Logger
}

const fallbackFaceLabel = "unlabelled-tool-face"

// denyEverything is the Policy New installs when Options.Policy is nil. It is
// not a widening of anything: an unconfigured face refuses, and says so.
type denyEverything struct{}

func (denyEverything) Decide(context.Context, tools.Origin, string, string, tools.Resource) tools.Decision {
	return tools.Decision{
		Allow:  false,
		Reason: "this tool face has no policy configured, so every call is refused",
		Code:   "ERR-TOOL-DENIED",
	}
}

// Server serves one face's configured tool families over MCP streamable HTTP,
// stateless and tools-only, through the official SDK's server. It owns no
// durable bytes, writes none, holds no session past the request that opened
// it, no result cache and no cursor.
type Server struct {
	opts Options

	// mcp is the face's SDK server and sdk the stateless streamable-HTTP
	// handler in front of it (face_mcp_server.go). toolSet is what mcp serves
	// right now (face_mcp_tools.go); bridge joins a call to its POST
	// (face_cancel_bridge.go); seen remembers which once-per-key receipts
	// were written.
	mcp     *mcp.Server
	sdk     http.Handler
	toolSet toolSet
	bridge  cancelBridge
	seen    sightings

	// served is the registry, policy and family names the face serves now
	// (face_families.go); watch notices a role edit while a client listens
	// (face_mcp_watch.go).
	served atomic.Pointer[servedFamilies]
	watch  roleWatch

	// schemaMarshalDrops counts definitions skipped from tools/list because
	// their InputSchema is not valid JSON (tools_list.go). A tool vanishing
	// from the served set produces no error on the wire, so this counter is
	// the only thing a test or an operator can assert against.
	drops atomic.Int64

	// access is the face's ACTIVE validated access snapshot. Every call pins the
	// pointer once at its start (access_gate.go), so a SetAccess is visible to
	// the next call and never splits one call across two tables.
	access atomic.Pointer[accessSnapshot]

	// bound is the literal address the listener got; the gate requires every
	// request's Host to equal it (listener_gate.go).
	bound atomic.Pointer[string]
}

// New returns a Server for one face.
func New(opts Options) *Server {
	if opts.MaxResultChars <= 0 {
		opts.MaxResultChars = DefaultMaxResultChars
	}
	if opts.Name == "" {
		opts.Name = "gormlin-palace"
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Label == "" {
		opts.Label = fallbackFaceLabel
	}
	if opts.Policy == nil {
		opts.Policy = denyEverything{}
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = MaxToolsBodyBytes
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	s := &Server{opts: opts}
	s.served.Store(&servedFamilies{registry: opts.Registry, policy: opts.Policy, families: append([]string(nil), opts.Families...)})
	s.watch.init()
	s.access.Store(&accessSnapshot{access: opts.Access.Clone(), revision: opts.ConfigRevision})
	s.mcp = s.newMCPServer()
	s.sdk = s.newSDKHandler()
	if opts.FaceID == "" {
		s.log().Warn("tool face built with no face id: writes carry no face principal", "effect", "writes_carry_no_face_principal", "receipt", true)
	}
	return s
}

// SetAccess swaps the face's active access table atomically, with no listener
// rebind. An invalid table is refused and the previous one stays active, which
// is why callers validate before they tell anyone the edit took effect.
func (s *Server) SetAccess(access seam.PalaceFaceAccess, revision uint64) error {
	if err := access.Validate(); err != nil {
		return err
	}
	s.access.Store(&accessSnapshot{access: access.Clone(), revision: revision})
	return nil
}

// Access returns a copy of the active access table and its revision.
func (s *Server) Access() (seam.PalaceFaceAccess, uint64) {
	snap := s.access.Load()
	return snap.access.Clone(), snap.revision
}

// Label reports this face's identity, for a caller that needs to name it.
func (s *Server) Label() string { return s.opts.Label }

// SchemaMarshalDrops returns how many times a registered definition was
// skipped from a tools/list response because its InputSchema would not parse
// as JSON.
func (s *Server) SchemaMarshalDrops() int64 { return s.drops.Load() }

// log returns this face's logger with the module and face label attached, so
// every record is selectable through `gormlin --debug=palace.toolface` (or
// the whole family through `--debug=palace`) with no source edit.
func (s *Server) log() *slog.Logger {
	return s.opts.Log.With(seam.LogKeyModule, moduleMCP, "face", s.opts.Label)
}

// moduleMCP and moduleHook are the two descendants
// named under seam.ModulePalaceToolFace. A dotted descendant needs no
// registration to be ENABLED by its parent (internal/diag/handler.go), but it
// does need one to be selected on its own; that registration belongs to the
// Store owner of internal/seam/modules.go and is recorded as a request.
const (
	moduleMCP  = string(seam.ModulePalaceToolFace) + ".mcp"
	moduleHook = string(seam.ModulePalaceToolFace) + ".hook"
)
