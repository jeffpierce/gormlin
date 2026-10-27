package conversation

import (
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Policy holds of a running turn live only in this process (wave B): a hold
// is gone at exit because the turn it paused is gone too. Nothing here is
// persisted; ids are opaque and unique so one process-wide registry serves
// every Store.
type policyHold struct {
	id, principal, conversation, operation seam.OpaqueID
	state, outcome, reason                 string
	revision                               uint64
	created, updated                       time.Time
	checkpoint                             seam.PolicyParkCheckpoint
	owner                                  policyParkOwner
	usage                                  seam.UsageAttemptView
	claimRevision                          uint64
	claim                                  *seam.SurfaceEndpoint
	command                                *seam.SendCommand
	accepted                               *seam.Accepted
}

type policyRuling struct {
	command seam.PolicyParkRulingCommand
	receipt seam.PolicyParkRulingReceipt
	owner   policyParkOwner
	digest  string
}

type policyRegistry struct {
	mu        sync.Mutex
	holds     map[seam.OpaqueID]*policyHold
	rulings   map[seam.OpaqueID]*policyRuling
	overrides map[seam.OpaqueID][]seam.PolicyRuleOverride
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

func (r *policyRegistry) sortedRulingIDs() []seam.OpaqueID {
	ids := make([]seam.OpaqueID, 0, len(r.rulings))
	for id := range r.rulings {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (h *policyHold) touch(state string) {
	h.state, h.updated = state, time.Now().UTC()
	h.revision++
}

func (g *policyRuling) touch(state, cause string) {
	g.receipt.State, g.receipt.UpdatedAt = state, time.Now().UTC()
	if cause != "" {
		g.receipt.Cause = cause
	}
}

func rfc3339Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// slogPolicy logs a policy decision point from code that has no Store logger.
func slogPolicy(msg string, args ...any) {
	slog.Info(msg, append([]any{"module", "conversation"}, args...)...)
}
