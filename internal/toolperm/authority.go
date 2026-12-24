package toolperm

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Deps are the authority's collaborators.
type Deps struct {
	// Security reads the live security section and its config revision. It is
	// called on every tool call, so it must be cheap and must not block.
	Security func() (seam.SecurityConfig, uint64)
	// FollowRuleLinks stores the folders that links in the rules lead to now.
	// It runs before a call with a path is decided, so also before one that
	// takes a link away: its error, about the paths the call takes away, refuses
	// the call. Nil when the rules have no store.
	FollowRuleLinks func(removed []string) error
	// Questions carries the Ask card to the operator (the ask_user service and
	// its bridge route).
	Questions *askuser.Service
	// Config persists "Always allow" as a rule.
	Config seam.ConfigControl
	Log    *slog.Logger
}

// Authority decides tool permissions and holds the conversation grants.
type Authority struct {
	deps Deps
	log  *slog.Logger

	mu          sync.Mutex
	grants      map[string]Grant
	boundGrants map[string][32]byte
	grantSeq    int
	grantEpoch  seam.OpaqueID
}

// New returns an Authority. Every dependency is required: a missing one is a
// wiring fault that must stop startup, not a state to work around at call time.
func New(deps Deps) (*Authority, error) {
	if deps.Security == nil || deps.Questions == nil || deps.Config == nil {
		return nil, errors.New("toolperm: Security, Questions and Config are required")
	}
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	return &Authority{deps: deps, log: log, grants: make(map[string]Grant), boundGrants: make(map[string][32]byte), grantEpoch: seam.NewOpaqueID()}, nil
}

func (a *Authority) security() (seam.SecurityConfig, uint64) { return a.deps.Security() }
