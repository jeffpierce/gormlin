// Package routing is route pools and Auto: a pool is a named, ordered list of
// exact members (account, route, model, effort, role), and for each accepted
// message a local decision model (Tev1 on the operator's Ollama) decides
// whether the efficient or the capable role answers it. See README.md.
package routing

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PoolRole is the role a member serves; empty means efficient.
type PoolRole string

// FailureMode is what a pool does when the chosen member cannot run; empty
// means fail.
type FailureMode string

const (
	// EffortAuto lets the decided role pick the member's effort: low for
	// efficient, high for capable.
	EffortAuto = "auto"

	// RoleEfficient answers what a fast low-cost model fully handles;
	// RoleCapable answers what needs the strongest model. The decision model
	// chooses one per message (decide.go).
	RoleEfficient PoolRole = "efficient"
	RoleCapable   PoolRole = "capable"

	// OnFailureFail is the default: a member that cannot run fails the turn.
	OnFailureFail FailureMode = "fail"
	// OnFailureNext is the opt-in: try the next member, reported every time.
	OnFailureNext FailureMode = "next"

	MaxMembers  = 16
	MaxPools    = 64
	maxNameRune = 64
)

// Member is one exact choice. Route carries the same fields as a model chip
// choice; admission resolves generations and the credential at send, so the
// pool never stores authority, only the operator's selection.
type Member struct {
	Route seam.RouteModelIntent `json:"route_model"`
	// Effort is "" (inherit the usual effort sources), "auto", or a level.
	Effort string `json:"effort,omitempty"`
	// Role is "efficient" or "capable"; empty means efficient.
	Role PoolRole `json:"role,omitempty"`
}

// EffectiveRole is the member's role with the empty default applied.
func (m Member) EffectiveRole() PoolRole {
	if m.Role == "" {
		return RoleEfficient
	}
	return m.Role
}

// Pool is a named list of members in tie-break order.
type Pool struct {
	ID   string `json:"pool_id"`
	Name string `json:"name"`
	// OnFailure is "fail" (default when empty) or "next".
	OnFailure FailureMode `json:"on_failure,omitempty"`
	Members   []Member    `json:"members"`
}

// FallbackEnabled reports the per-pool opt-in "on failure, try the next member".
func (p Pool) FallbackEnabled() bool { return p.OnFailure == OnFailureNext }

// Validate checks the pool alone; name uniqueness is the Store's job.
func (p Pool) Validate() error {
	name := strings.TrimSpace(p.Name)
	if name == "" || name != p.Name || utf8.RuneCountInString(name) > maxNameRune || strings.ContainsFunc(name, isControl) {
		return fmt.Errorf("pool name must be 1-%d characters with no leading, trailing or control characters", maxNameRune)
	}
	if p.OnFailure != "" && p.OnFailure != OnFailureFail && p.OnFailure != OnFailureNext {
		return fmt.Errorf("pool %q: on_failure must be %q or %q", p.Name, OnFailureFail, OnFailureNext)
	}
	if len(p.Members) == 0 || len(p.Members) > MaxMembers {
		return fmt.Errorf("pool %q: needs 1-%d members, has %d", p.Name, MaxMembers, len(p.Members))
	}
	for i, m := range p.Members {
		if m.Route.IsPool() || !m.Route.SelectionComplete() {
			return fmt.Errorf("pool %q member %d: must name one exact account, route and model", p.Name, i+1)
		}
		switch m.Role {
		case "", RoleEfficient, RoleCapable:
		default:
			return fmt.Errorf("pool %q member %d: role %q is not efficient or capable", p.Name, i+1, m.Role)
		}
		if m.Effort != "" && m.Effort != EffortAuto && (!seam.ValidReasoningEffort(m.Effort)) {
			return fmt.Errorf("pool %q member %d: effort %q is not a valid level", p.Name, i+1, m.Effort)
		}
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
