package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadChildResultPublication(ctx context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultPublication, error) {
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultPublication{}, err
	}
	if !boundedIdentity(string(resultID), 512) {
		return seam.ChildResultPublication{}, admissionProtocol("child_result_id", "The child result identity is invalid.")
	}
	return s.readChildPublicationTx(ctx, nil, producer, resultID)
}

// readChildPublicationTx returns the publication this process made for a
// captured result, after checking it still belongs to that result and parent.
func (s *Store) readChildPublicationTx(ctx context.Context, _ catalogReader, producer *WorkProducer, resultID seam.OpaqueID) (out seam.ChildResultPublication, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	st.mu.Lock()
	out, ok := st.published[resultID]
	st.mu.Unlock()
	if !ok {
		return seam.ChildResultPublication{}, conversationMissing("child_publication_missing")
	}
	obs, err := readChildResultTx(ctx, nil, producer, resultID)
	if err != nil {
		return seam.ChildResultPublication{}, err
	}
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return seam.ChildResultPublication{}, admissionProtocol("local_abandon_capture_only", "Local abandonment is an unknown outcome. It has no parent publication receipt; explicitly retry the task after acknowledging the unknown remote effects.")
	}
	if out.SchemaVersion != seam.ChildResultPublicationSchema || out.ResultID != resultID || out.ResultReceiptID != obs.ReceiptID || out.Wake.Producer != producer.identity || out.Wake.ParentWorkOriginID == nil || *out.Wake.ParentWorkOriginID != obs.ChildWorkOriginID ||
		out.Wake.Source.ConversationID != obs.Parent.ConversationID || out.Wake.Source.StandingAgentID != obs.Parent.StandingAgentID || out.Wake.Destination.StandingAgentID != obs.Parent.StandingAgentID {
		return seam.ChildResultPublication{}, admissionProtocol("child_publication_parent", "The publication does not belong to this result and parent.")
	}
	return out, nil
}
