package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type archiveChildDisposition string

const (
	archiveChildOriginal    archiveChildDisposition = "original_consumed"
	archiveChildReplacement archiveChildDisposition = "operator_replacement_consumed"
)

type archiveChildEvidence struct {
	disposition archiveChildDisposition
	itemID      seam.OpaqueID
	// undelivered names a tool-boundary delivery of this result that was queued
	// into a turn but never confirmed delivered. It is reported, never a refusal.
	undelivered string
}

// archiveLineageChildEvidence classifies only committed items in the exact
// validated lineage. A missing match is not proof of absence in a later rehome.
func (s *Store) archiveLineageChildEvidence(ctx context.Context, lineage []seam.OpaqueID, result seam.OpaqueID, publicationItems map[seam.OpaqueID]bool) (archiveChildEvidence, error) {
	var found archiveChildEvidence
	for _, id := range lineage {
		files, err := s.archiveTranscriptView(id)
		if err != nil {
			return found, fmt.Errorf("read child delivery evidence in %s: %w", id, err)
		}
		evidence, err := files.archiveChildEvidence(ctx, id, result, publicationItems)
		if err != nil {
			return found, fmt.Errorf("read child delivery evidence in %s: %w", id, err)
		}
		if evidence.undelivered != "" {
			found.undelivered = evidence.undelivered
		}
		if evidence.disposition == "" {
			continue
		}
		if found.disposition != "" && (found.itemID != evidence.itemID || found.disposition != evidence.disposition) {
			return found, fmt.Errorf("child result %s has conflicting committed inbox evidence", result)
		}
		found.disposition, found.itemID = evidence.disposition, evidence.itemID
	}
	return found, nil
}

func (f *TranscriptFiles) archiveChildEvidence(ctx context.Context, conversation, result seam.OpaqueID, publicationItems map[seam.OpaqueID]bool) (archiveChildEvidence, error) {
	var found archiveChildEvidence
	if err := ctx.Err(); err != nil {
		return found, err
	}
	indexed, _, indexErr := readDeliveryIndex(ctx, f, string(conversation), "archive_child_evidence", transcriptIndexStrict, indexedArchiveChildEvidence(conversation, result, publicationItems))
	if !deliveryIndexUnwired(indexErr) {
		return indexed, indexErr
	}
	defer f.lockConv(string(conversation), "archive_child_evidence")()
	state, _, _, err := f.state(string(conversation))
	if err != nil {
		return found, err
	}
	projection, err := keptCommitted(state, string(conversation))
	if err != nil {
		return found, err
	}
	return classifyArchiveChildEvidence(conversation, result, publicationItems, state.ordered, projection.entries)
}

func classifyArchiveChildEvidence(conversation, result seam.OpaqueID, publicationItems map[seam.OpaqueID]bool, lines []transcriptFileLine, committed map[string]bool) (archiveChildEvidence, error) {
	var found archiveChildEvidence
	source := restartSourceRefPrefix + string(result)
	accept := func(itemID seam.OpaqueID, origin seam.InboxOrigin, edited seam.OpaqueID, marker *seam.InboxChildResult, ref string) error {
		if ref != source {
			if marker != nil && marker.ResultID == result {
				return fmt.Errorf("result %s marker has a different source", result)
			}
			return nil
		}
		if itemID == "" || origin != seam.InboxOriginAgent {
			return fmt.Errorf("result %s has incomplete inbox ownership", result)
		}
		var disposition archiveChildDisposition
		switch {
		case edited != "" && marker == nil && publicationItems[itemID]:
			disposition = archiveChildReplacement
		case edited == "" && marker != nil && marker.Kind == seam.InboxChildResultV1 && marker.ResultID == result:
			disposition = archiveChildOriginal
		case edited == "" && marker == nil && publicationItems[itemID]:
			// Older host publications predate the declaration; exact retained wake
			// identity is the same authority used by transcript marker backfill.
			disposition = archiveChildOriginal
		default:
			return fmt.Errorf("result %s inbox evidence lacks exact original or operator-replacement identity", result)
		}
		if found.disposition != "" && (found.itemID != itemID || found.disposition != disposition) {
			return fmt.Errorf("result %s has conflicting committed inbox items", result)
		}
		found.disposition, found.itemID = disposition, itemID
		return nil
	}
	for _, line := range lines {
		if line.Kind != "message" || line.Message == nil || committed != nil && !committed[line.EntryID] {
			continue
		}
		if line.Role == "user" {
			for _, item := range line.Message.InboxItems {
				if item.ConversationID != "" && item.ConversationID != conversation && item.SourceRef == source {
					return found, fmt.Errorf("result %s inbox conversation differs from its transcript", result)
				}
				if err := accept(item.ItemID, item.Origin, item.EditedBy, item.ChildResult, item.SourceRef); err != nil {
					return found, err
				}
			}
		}
		if line.Message.WorkingTurns != nil {
			for _, turn := range line.Message.WorkingTurns.Turns {
				for _, link := range turn.ControlLinks {
					if link.InboxSourceRef != source {
						if link.InboxChildResult != nil && link.InboxChildResult.ResultID == result {
							return found, fmt.Errorf("result %s marker has a different source", result)
						}
						continue
					}
					if link.InboxDeliveryState != seam.InboxStateDelivered {
						found.undelivered = fmt.Sprintf("tool-boundary delivery %s is %q, not delivered", link.InboxItemID, link.InboxDeliveryState)
						continue
					}
					if err := accept(link.InboxItemID, link.InboxOrigin, link.InboxEditedBy, link.InboxChildResult, link.InboxSourceRef); err != nil {
						return found, err
					}
				}
			}
		}
	}
	return found, nil
}

func indexedArchiveChildEvidence(conversation, result seam.OpaqueID, publicationItems map[seam.OpaqueID]bool) func(*deliveryIndexRead) (archiveChildEvidence, error) {
	return func(r *deliveryIndexRead) (archiveChildEvidence, error) {
		var found archiveChildEvidence
		refs, err := indexedSourceCandidates(r, restartSourceRefPrefix+string(result), result)
		if err != nil {
			return found, err
		}
		var last string
		for _, ref := range refs {
			if ref.Entry == last {
				continue
			}
			last = ref.Entry
			pub, err := readInboxPage[inboxIndexPublication](r, inboxIndexKey("publication", seam.OpaqueID(ref.Entry)))
			if err != nil {
				return found, err
			}
			if pub.Entry == "" {
				continue
			}
			line, err := r.line(ref.Entry, ref.Ordinal)
			if err != nil {
				return found, err
			}
			if line.Kind != "message" || line.Message == nil {
				return found, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			evidence, err := classifyArchiveChildEvidence(conversation, result, publicationItems, []transcriptFileLine{line}, nil)
			if err != nil {
				return found, err
			}
			if evidence.undelivered != "" {
				found.undelivered = evidence.undelivered
			}
			if evidence.disposition == "" {
				continue
			}
			if found.disposition != "" && (found.disposition != evidence.disposition || found.itemID != evidence.itemID) {
				return found, fmt.Errorf("result %s has conflicting committed inbox items", result)
			}
			found.disposition, found.itemID = evidence.disposition, evidence.itemID
		}
		return found, nil
	}
}
