package conversation

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	policyParkDefaultPageSize = 50
	policyParkMaxPageSize     = 100
)

// ReadPolicyParks lists the active holds of this process, body-free.
func (s *Store) ReadPolicyParks(_ context.Context, query seam.PolicyParkQuery) (seam.PolicyParkPage, error) {
	out := seam.PolicyParkPage{Items: make([]seam.PolicyParkView, 0)}
	if s == nil || query.PrincipalID == "" {
		return out, journalError(seam.CodeProtocolUnqualified, "park_query_identity", "A conversation principal is required.")
	}
	limit := query.Limit
	if limit == 0 {
		limit = policyParkDefaultPageSize
	}
	if limit < 1 || limit > policyParkMaxPageSize {
		return out, journalError(seam.CodeProtocolUnqualified, "park_query_limit", "The policy park page size is outside its supported range.")
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	var scoped []*policyHold
	for _, h := range policyHolds.holds {
		if h.principal == query.PrincipalID && policyParkIsActive(h.state) && (query.OperationID == "" || h.operation == query.OperationID) {
			scoped = append(scoped, h)
		}
	}
	sort.Slice(scoped, func(i, j int) bool { return scoped[i].id < scoped[j].id })
	out.Total = int64(len(scoped))
	for _, h := range scoped {
		if h.id <= query.After {
			continue
		}
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		out.Items = append(out.Items, h.view())
	}
	return out, nil
}

func (h *policyHold) view() seam.PolicyParkView {
	return seam.PolicyParkView{ParkID: h.id, PrincipalID: h.principal, ConversationID: h.conversation, OperationID: h.operation,
		AttemptID: h.id, StandingAgentID: h.usage.Attribution.StandingAgentID, State: h.state, Reason: h.reason,
		Revision: h.revision, CreatedAt: h.created, UpdatedAt: h.updated, RequestPolicy: h.usage.PolicyDecision,
		TimePolicy: h.usage.TimePolicyDecision, MoneyPolicy: h.usage.MoneyPolicyDecision}
}

var _ seam.PolicyParkReader = (*Store)(nil)
