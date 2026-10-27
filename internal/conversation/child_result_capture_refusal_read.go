package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadChildResultCaptureRefusals(ctx context.Context, request seam.ChildResultCaptureRefusalRequest) (seam.ChildResultCaptureRefusalPage, error) {
	var out seam.ChildResultCaptureRefusalPage
	if s == nil || s.ledger == nil || request.Endpoint.EndpointID == "" || request.Endpoint.Generation <= 0 || request.Endpoint.PrincipalID == "" || request.Endpoint.HostID == "" ||
		!boundedIdentity(string(request.ParentConversationID), 512) || request.AfterSequence < 0 || request.Limit < 0 || request.Limit > 100 {
		return out, admissionProtocol("capture_refusal_read_request", "The child capture refusal request is incomplete or outside its bounds.")
	}
	limit := request.Limit
	if limit == 0 {
		limit = 25
	}
	if err := requireEndpointTx(ctx, nil, request.Endpoint); err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	st.mu.Lock()
	var matched []seam.ChildResultCaptureRefusal
	for _, r := range st.refusals {
		rec, ok := st.origins[r.ChildWorkOriginID]
		if ok && r.ParentConversationID == request.ParentConversationID && rec.Admission.Producer.PrincipalID == request.Endpoint.PrincipalID && r.Sequence > request.AfterSequence {
			matched = append(matched, r)
		}
	}
	st.mu.Unlock()
	out.SchemaVersion = seam.ChildResultCaptureRefusalSchema
	out.Refusals = make([]seam.ChildResultCaptureRefusal, 0, min(len(matched), limit))
	if len(matched) > limit {
		out.HasMore = true
		matched = matched[:limit]
	}
	out.ThroughSequence = request.AfterSequence
	for _, refusal := range matched {
		out.Refusals = append(out.Refusals, refusal)
		out.ThroughSequence = refusal.Sequence
	}
	if raw, marshalErr := json.Marshal(out); marshalErr != nil || len(raw) > 16<<20 {
		return seam.ChildResultCaptureRefusalPage{}, admissionProtocol("capture_refusal_read_bounds", "The child capture refusal page exceeds its read bound.")
	}
	return out, nil
}
