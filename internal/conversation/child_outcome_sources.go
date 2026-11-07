package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildOutcomeSources discovers actual retained sources; capture still
// validates the entire source through the authoritative C6 reader.
func (s *Store) ReadChildOutcomeSources(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID, afterKey string, limit int) (out seam.ChildOutcomeSourcePage, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if !boundedIdentity(string(origin), 512) || len(afterKey) > 600 {
		return out, admissionProtocol("source_page_shape", "The child source cursor is invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return out, admissionProtocol("source_page_limit", "The child source page limit is invalid.")
	}
	if _, err = s.readChildOriginEvidence(ctx, producer, origin); err != nil {
		return out, err
	}
	// The sources other owners retain (provider result, decision, recovery,
	// abandon, operator stop) come from them; the pre-admission stop is ours.
	candidates, err := joinChildOutcomeCandidates(ctx, origin, afterKey, limit+1)
	if err != nil {
		return out, err
	}
	if stop, stopErr := s.childStop(origin); stopErr != nil {
		return out, stopErr
	} else if stop != nil {
		candidates = append(candidates, seam.ChildOutcomeSource{Key: childSourceStop + ":" + string(stop.ReceiptID),
			Source: seam.ChildResultSource{Kind: childSourceStop, OperationID: stop.OperationID, ReceiptID: stop.ReceiptID}})
	}
	sort.Slice(candidates, func(a, b int) bool { return candidates[a].Key < candidates[b].Key })
	kept := candidates[:0]
	for _, item := range candidates {
		if item.Key > afterKey {
			kept = append(kept, item)
		}
	}
	candidates = kept
	for _, item := range candidates {
		if err = validateChildResultSource(item.Source); err != nil {
			return out, err
		}
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	out.ThroughKey = afterKey
	out.Sources = make([]seam.ChildOutcomeSource, 0, limit)
	if len(candidates) > limit {
		out.HasMore = true
		candidates = candidates[:limit]
	}
	for _, item := range candidates {
		out.ThroughKey = item.Key
		if s.captureRefused(origin, item.Source) {
			continue
		}
		out.Sources = append(out.Sources, item)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(raw) > 16<<20 {
		return seam.ChildOutcomeSourcePage{}, admissionProtocol("source_page_bounds", "The child source page exceeds its read bound.")
	}
	return out, nil
}

// ReadConversationCoordinate reads an exact historical conversation identity,
// never the current Main route or selected UI attachment.
func (s *Store) ReadConversationCoordinate(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if !boundedIdentity(string(id), 512) {
		return seam.ConversationCoordinate{}, admissionProtocol("coordinate_identity", "The conversation identity is invalid.")
	}
	return readCoordinate(ctx, id)
}

// ReadHistoricalConversationCoordinate is ReadConversationCoordinate that also resolves an archived
// conversation, for retained records (a Jobs run's parent) that must keep resolving after an archive.
func (s *Store) ReadHistoricalConversationCoordinate(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if !boundedIdentity(string(id), 512) {
		return seam.ConversationCoordinate{}, admissionProtocol("coordinate_identity", "The conversation identity is invalid.")
	}
	return readHistoricalCoordinate(ctx, id)
}
