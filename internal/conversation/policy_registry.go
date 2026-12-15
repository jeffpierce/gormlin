package conversation

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Policy holds are kept in this registry while a process runs and are durable
// as "policy_hold" transcript facts (policy_hold_facts.go); boot interrupts
// unresolved historical holds without restoring grants. One process-wide registry
// serves every Store.
type policyHold struct {
	id, principal, conversation, operation seam.OpaqueID
	state, outcome, reason                 string
	revision                               uint64
	created, updated                       time.Time
	checkpoint                             seam.PolicyParkCheckpoint
	owner                                  policyParkOwner
	usage                                  seam.UsageAttemptView
	claim                                  *seam.SurfaceEndpoint
	command                                *seam.SendCommand
	accepted                               *seam.Accepted
	store                                  *Store
}

type policyRuling struct {
	command seam.PolicyParkRulingCommand
	receipt seam.PolicyParkRulingReceipt
	owner   policyParkOwner
	digest  string
	store   *Store
	// seq orders rulings by when this process recorded them.
	seq uint64
}

type policyRegistry struct {
	mu        sync.Mutex
	holds     map[seam.OpaqueID]*policyHold
	rulings   map[seam.OpaqueID]*policyRuling
	overrides map[seam.OpaqueID][]seam.PolicyRuleOverride
	// rulingSeq is the last ruling sequence handed out.
	rulingSeq uint64
}

var policyHolds = &policyRegistry{holds: map[seam.OpaqueID]*policyHold{}, rulings: map[seam.OpaqueID]*policyRuling{},
	overrides: map[seam.OpaqueID][]seam.PolicyRuleOverride{}}

// activeForOperation returns the single active hold of an operation. Caller holds mu.
func (r *policyRegistry) activeForOperation(operation seam.OpaqueID) *policyHold {
	for _, h := range r.holds {
		if h.operation == operation && policyParkIsActive(h.state) {
			return h
		}
	}
	return nil
}

// activeRuling returns the unresolved ruling of a hold. Caller holds mu.
func (r *policyRegistry) activeRuling(park seam.OpaqueID) *policyRuling {
	for _, g := range r.rulings {
		switch g.receipt.State {
		case "pending", "ready", "resuming", "cancel_requested":
			if g.receipt.ParkID == park {
				return g
			}
		}
	}
	return nil
}

func (h *policyHold) touch(state string) {
	h.state, h.updated = state, time.Now().UTC()
	h.revision++
	if !policyParkIsActive(state) {
		h.command, h.accepted = nil, nil
		h.persistSettled()
	}
	policyParkChanged()
}

func (g *policyRuling) touch(state, cause string) {
	g.receipt.State, g.receipt.UpdatedAt = state, time.Now().UTC()
	if cause != "" {
		g.receipt.Cause = cause
	}
	if g.store != nil {
		g.persistLogged()
	}
	policyParkChanged()
}

// slogPolicy logs a policy decision point from code that has no Store logger.
func slogPolicy(msg string, args ...any) {
	slog.Info(msg, append([]any{"module", "conversation"}, args...)...)
}
