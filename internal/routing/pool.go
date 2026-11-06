// Package routing is route pools and Auto: a pool is a named, ordered list of
// exact members (account, route, model, effort, level), and for each accepted
// message a local decision model (Tev1 on the operator's Ollama) scores it on
// four ordered levels; the member for that level answers. See README.md.
package routing

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FailureMode is what a pool does when the chosen member cannot run; empty
// means fail.
type FailureMode string

const (
	// EffortAuto lets the decision model judge the member's effort for each
	// message (question.go, the effort question), independently of the level.
	EffortAuto = "auto"

	// Levels is the number of ordered levels the decision model scores a
	// message on (question.go): 0 implement, 1 reconcile, 2 join, 3 plan.
	Levels   = 4
	MaxLevel = Levels - 1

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
	// Level is the decided level (0-3) this member answers. The operator sets
	// it explicitly on a saved pool; Auto sets it from the price order.
	Level *int `json:"level"`
}

// LevelOf is the member's level, or -1 when it has none.
func (m Member) LevelOf() int {
	if m.Level == nil {
		return -1
	}
	return *m.Level
}

// LevelPtr is a level as the Member field carries it.
func LevelPtr(level int) *int { return &level }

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
		if level := m.LevelOf(); level < 0 || level > MaxLevel {
			return fmt.Errorf("pool %q member %d: choose a level from 0 to %d", p.Name, i+1, MaxLevel)
		}
		if m.Effort != "" && m.Effort != EffortAuto && (!seam.ValidReasoningEffort(m.Effort)) {
			return fmt.Errorf("pool %q member %d: effort %q is not a valid level", p.Name, i+1, m.Effort)
		}
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
