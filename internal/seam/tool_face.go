// W-native; no quarry provenance. reference only: the quarry's
// internal/mcp/server/server.go Options carried the same settings as
// bring-up arguments with no configuration authority behind them.
//
// tool_face.go is the canonical definition of the Palace tool face's
// configuration and of the state every consumer reads back
// (palace-tool-face.v1.md; port manifest section 9 row "none (written fresh
// in W, no provenance header) -> internal/seam/tool_face.go"). It holds the
// config shape, the face identity rule, listen-address validation and the
// observable face state. It holds no transport: internal/toolface owns that,
// and nothing here imports it.
//
// The hook request and response shapes the manifest also lists for this file
// live in internal/toolface/hook_payload.go, written there by the hook leaf
// before this file existed. They are wire-local to the hook endpoint and have
// exactly one reader, so they are referenced rather than copied here: one
// authoritative definition, per CLAUDE.md.
package seam

import (
	"fmt"
	"net"
	"strings"
)

// DefaultFaceListen is the configured default: loopback, ephemeral port. Port
// 0 is usable because the face binds its own listener and reports the address
// it actually got (palace-tool-face.v1.md).
const DefaultFaceListen = "127.0.0.1:0"

// DefaultFaceLabel is the default operator-supplied label, matching the
// `palace.tool_face` config shape ruled by prime on 2026-09-21 21:40:
// `{enabled: false, label: "local", listen: "127.0.0.1:0", families: [],
// hook_enabled: false}`.
const DefaultFaceLabel = "local"

// FaceOriginKind is the tools.Origin Kind every dispatch from a face carries.
// The Kind and its Policy are implemented by the tools owner in
// internal/tools/policy.go (ruling 26, and ruling 50: that package is touched
// by that owner alone); this constant is the one spelling both sides agree on.
const FaceOriginKind = "tool-face"

// FaceConfig is one face's configuration, owned by the configuration
// authority under `palace.tool_face`. A face serves exactly the families
// Families names: a family it does not name is neither listed nor callable,
// and the hook is a separate capability, so HookEnabled with an empty
// Families is a valid face that serves the hook and no tool.
//
// ID and Access arrived with the faces list (docs/contracts/
// palace-face-access.md section 3). ID is the stable identity, separate from
// Label and Listen, and is what the writer stamp's face principal names.
// Access is the face's database table; the zero value means default read.
type FaceConfig struct {
	ID          string           `json:"id,omitempty"`
	Enabled     bool             `json:"enabled"`
	Label       string           `json:"label"`
	Listen      string           `json:"listen"`
	Families    []string         `json:"families"`
	HookEnabled bool             `json:"hook_enabled"`
	Access      PalaceFaceAccess `json:"access"`
	// Role is the standing agent whose role this face serves: tools/list and
	// tools/call are limited to that role's admitted tools (the same resolver
	// a turn uses). Required on an enabled face; there is no default.
	Role string `json:"role,omitempty"`
	// AllowRemote lets Listen be a non-loopback address. Off by default; a face
	// bound with it says so in its listening receipt.
	AllowRemote bool `json:"allow_remote,omitempty"`
}

// Identity returns this face's own identity: the operator-supplied label,
// defaulting to its configured listen address. It is presented as
// tools.Origin{Kind: FaceOriginKind, ID: Identity()} on every dispatch.
//
// A shared constant identity is refused: the quarry's every-face-one-
// pseudo-agent defect made a per-agent grant written for one port apply to
// all of them, and one face's cached allow verdict become every face's
// permanently. No caller-supplied identity is ever accepted here.
func (c FaceConfig) Identity() string {
	if label := strings.TrimSpace(c.Label); label != "" {
		return label
	}
	if listen := strings.TrimSpace(c.Listen); listen != "" {
		return listen
	}
	return DefaultFaceLabel
}

// ListenAddress returns the configured listen address, defaulting to
// DefaultFaceListen so an enabled face with no address still binds loopback
// rather than every interface (a bare ":0" would bind all of them).
func (c FaceConfig) ListenAddress() string {
	if listen := strings.TrimSpace(c.Listen); listen != "" {
		return listen
	}
	return DefaultFaceListen
}

// ValidateFaceListen checks the listen address shape. The operator chooses the
// interface; the app does not impose a loopback-only policy.
func ValidateFaceListen(address string) error {
	trimmed := strings.TrimSpace(address)
	if trimmed == "" {
		return fmt.Errorf("tool face listen address is empty")
	}
	_, port, err := net.SplitHostPort(trimmed)
	if err != nil {
		return fmt.Errorf("tool face listen address %q is not host:port: %w", address, err)
	}
	if port == "" {
		return fmt.Errorf("tool face listen address %q has no port; use 0 for an ephemeral port", address)
	}
	return nil
}

// FaceState is what every consumer reads back: the diagnostics receipt, the
// Admin > Integrations row, and the bring-up log line. The effective address
// is reported, never assumed, so a face configured with port 0 still tells
// the operator the port it got.
type FaceState struct {
	// Configured is true when `palace.tool_face` named this face at all,
	// separating "not set up" from "set up and not serving".
	Configured bool `json:"configured"`
	// Serving is true only while a listener is actually accepting.
	Serving bool `json:"serving"`
	// ID is the face's stable id (FaceConfig.ID), the one the writer stamp's
	// face principal names.
	ID string `json:"id,omitempty"`
	// Label is the face identity stamped on every dispatch.
	Label string `json:"label"`
	// Access is the ACTIVE access table: the one the face's gate is deciding
	// with right now, which an Admin row compares with the saved config.
	Access PalaceFaceAccess `json:"access"`
	// Listen is the configured address; Address is the one actually bound.
	Listen  string `json:"listen"`
	Address string `json:"address,omitempty"`
	// Role is the standing agent whose tools this face serves; AllowRemote is
	// whether it may be bound off loopback. Both are shown on the Admin row.
	Role        string `json:"role,omitempty"`
	AllowRemote bool   `json:"allow_remote,omitempty"`
	// PreviousAddress is set by a rebind, so both addresses are reported.
	PreviousAddress string `json:"previous_address,omitempty"`
	// Families is what this face serves; Unavailable names a configured
	// family that could not be mounted, reported rather than silently
	// dropped.
	Families    []string `json:"families"`
	Unavailable []string `json:"unavailable,omitempty"`
	HookEnabled bool     `json:"hook_enabled"`
	// ConfigRevision is the configuration revision this state was built
	// under.
	ConfigRevision uint64 `json:"config_revision"`
	// Cause is the exact reason a configured face is not serving: a refused
	// address, an occupied port, a failed rebind. Empty while serving.
	Cause string `json:"cause,omitempty"`
	// Source names where the selection came from, so a launch flag is never
	// mistaken for a stored configuration value.
	Source string `json:"source,omitempty"`
}

// FaceStateWord is the one-word state the Admin row shows beside its glyph.
// The vocabulary is deliberately small and exact: a face is off, serving, or
// failed with a cause.
func (s FaceState) FaceStateWord() string {
	switch {
	case !s.Configured:
		return "unconfigured"
	case s.Serving:
		return "serving"
	case s.Cause != "":
		return "failed"
	default:
		return "stopped"
	}
}
