package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readColdChildProviderResult discovers the original command without trusting
// a caller-provided replacement, then requires the same retained-history epoch
// at each qualification step. A missing or changed history remains unknown.
// A caller that pinned the history (PinRetainedHistory) reads one instant of
// it: what this reads (the result source, its admission and its terminal
// result) is never rewritten once retained, so lines appended meanwhile cannot
// change its answer and do not fail it.
func (s *Store) readColdChildProviderResult(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID, source seam.ChildResultSource) (seam.Result, seam.OpaqueID, error) {
	var zero seam.Result
	after := ""
	var version uint64
	haveVersion := false
	var candidate *retainedWorkResultSource
	for {
		page, epoch, err := s.scanRetainedWorkResults(ctx, origin, producer.identity, after, 100)
		if err != nil {
			return zero, "", err
		}
		if haveVersion && version != epoch {
			return zero, "", fmt.Errorf("child result history changed during discovery")
		}
		version = epoch
		haveVersion = true
		for i := range page.Sources {
			item := page.Sources[i]
			if item.Source.Source.ReceiptID != source.ReceiptID {
				continue
			}
			if item.Source.Source != source || candidate != nil {
				return zero, "", admissionConflict("child_result_source_changed", "The retained child result source is ambiguous or changed.")
			}
			candidate = &item
		}
		if !page.HasMore {
			break
		}
		if len(page.Sources) == 0 {
			return zero, "", fmt.Errorf("child result discovery did not advance")
		}
		after = page.Sources[len(page.Sources)-1].Source.Key
	}
	if candidate == nil {
		return zero, "", conversationMissing("child_result_provider_result_missing")
	}
	occurrence, epoch, err := s.scanRetainedWorkCommand(ctx, candidate.CommandID)
	if err != nil {
		return zero, "", err
	}
	entry := occurrence.Admission
	if epoch != version || !occurrence.Found || occurrence.Legacy || entry == nil || entry.Origin.Work == nil || entry.Origin.Work.Producer != producer.identity || entry.Command.WorkOriginID != origin || entry.Accepted.OperationID != source.OperationID || entry.Accepted.ReceiptID != source.ReceiptID {
		return zero, "", fmt.Errorf("child result admission identity or history changed")
	}
	result, epoch, err := s.readRetainedWorkFullResult(ctx, producer, entry.Command, source.OperationID, source.ReceiptID)
	if err != nil {
		return zero, "", err
	}
	if epoch != version {
		return zero, "", fmt.Errorf("child result history changed during qualification")
	}
	return result, entry.Origin.Work.InvocationID, nil
}
