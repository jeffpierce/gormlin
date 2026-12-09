package conversation

import (
	"context"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalChildAdmissions returns the durable assignments for this conversation
// or a committed predecessor. Jobs workers use the same child assignment store.
func (s *Store) ReadGoalChildAdmissions(ctx context.Context, conversation seam.OpaqueID) ([]seam.ChildAdmission, error) {
	if err := s.LoadChildAdmissions(); err != nil {
		return nil, err
	}
	st, err := s.childStateEntry()
	if err != nil {
		return nil, err
	}
	chain, err := recordedConversationPredecessors(ctx, conversation)
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []seam.ChildAdmission
	for i, records := range []map[seam.OpaqueID]childOriginRecord{st.origins, st.light} {
		for id, rec := range records {
			if _, loaded := st.origins[id]; loaded && i == 1 {
				continue
			}
			if slices.Contains(chain, rec.Admission.Child.ConversationID) {
				out = append(out, rec.Admission)
			}
		}
	}
	slices.SortFunc(out, func(a, b seam.ChildAdmission) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}
