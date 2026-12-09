package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sourceRefAbsent is the construction branch's pre-index reader.
func (f *TranscriptFiles) sourceRefAbsent(conversationID, sourceRef string) (bool, error) {
	path, _, err := f.path(conversationID)
	if err != nil {
		return false, err
	}
	started := time.Now()
	var size int64
	if info, statErr := statTranscript(path); statErr == nil {
		size = info.Size()
	}
	if transcriptMentions(path, sourceRef) {
		return false, nil
	}
	noteTranscriptRead("wake_by_source", readAvoided, "prefilter", size, time.Since(started))
	return true, nil
}

func (w inboxIndexWriter) applyQueue(q inboxQueueLine, ref inboxIndexRef) error {
	if q.ItemID == "" {
		return nil
	}
	key := inboxIndexKey("item", q.ItemID)
	item, err := deliveryPage[inboxIndexItem](w.get(key))
	if err != nil {
		return err
	}
	ref.Kind = "queue"
	item.Refs = append(item.Refs, ref)
	waitingChanged := false
	switch {
	case q.Op == inboxLineSettle:
		waitingChanged = !item.Settled && item.First != ""
		item.Settled = true
	case q.Op == inboxLineReview:
		item.Review = q.Cause
	case q.Item != nil:
		if item.First == "" {
			waitingChanged = !item.Settled
			item.First = ref.Entry
			item.Arrival.Ordinal = ref.Ordinal
			if q.Replay != nil && q.Replay.Epoch != "" {
				epochKey := inboxIndexKey("epoch", q.Replay.Epoch)
				epoch, err := deliveryPage[int](w.get(epochKey))
				if err != nil {
					return err
				}
				if epoch == 0 {
					epoch = ref.Ordinal
					if err := w.put(epochKey, epoch); err != nil {
						return err
					}
				}
				item.Arrival = inboxArrivalPosition{Ordinal: epoch, Sequence: q.Item.ArrivalSequence}
			}
		}
		item.Latest = ref.Entry
	}
	if err := w.retain(q.ItemID, item.Refs); err != nil {
		return err
	}
	if err := w.put(key, item); err != nil {
		return err
	}
	if waitingChanged {
		return w.setWaiting(q.ItemID, ref.Ordinal, !item.Settled)
	}
	return nil
}

func (w inboxIndexWriter) setWaiting(id seam.OpaqueID, ordinal int, waiting bool) error {
	items, err := deliveryPage[map[seam.OpaqueID]int](w.get("waiting"))
	if err != nil {
		return err
	}
	if items == nil {
		items = make(map[seam.OpaqueID]int)
	}
	if waiting {
		items[id] = ordinal
	} else {
		delete(items, id)
	}
	return w.put("waiting", items)
}

// publishInboxIndex receives the committed fold's newly published pair, never
// provisional candidates. A base head uses a nil pair. A sticky committed
// refusal is recorded with refuse(ordinal, "committed") by the same writer.
func publishInboxIndex(p transcriptDeliveryPages, publication transcriptIndexCompleteLine, committedEntries []string) error {
	w := inboxIndexWriter{p}
	root, err := deliveryPage[inboxIndexRoot](w.get(""))
	if err != nil {
		return err
	}
	if !root.HasHead {
		root.HasHead = true
		if err := w.put("", root); err != nil {
			return err
		}
	}
	ref := inboxIndexPublication{Entry: publication.Line.EntryID, Ordinal: publication.Position.Ordinal,
		Kind: publication.Line.Kind, Operation: publication.Line.OperationID}
	for _, entry := range committedEntries {
		ids, err := deliveryPage[[]seam.OpaqueID](w.get(inboxIndexKey("entry_items", seam.OpaqueID(entry))))
		if err != nil {
			return err
		}
		// Source-only evidence (missing item ID) must still be examined.
		if ids == nil {
			continue
		}
		if err := w.put(inboxIndexKey("publication", seam.OpaqueID(entry)), ref); err != nil {
			return err
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			key := inboxIndexKey("item", id)
			item, err := deliveryPage[inboxIndexItem](w.get(key))
			if err != nil {
				return err
			}
			if !item.Settled && item.First != "" {
				if err := w.setWaiting(id, 0, false); err != nil {
					return err
				}
			}
			item.Settled = true
			if err := w.put(key, item); err != nil {
				return err
			}
		}
	}
	return nil
}

// Keep compatibility with checkpoints written before the section's first
// nonempty page. Real page read failures still propagate.
func isIndexedMessage(ref inboxIndexRef) bool {
	return ref.Kind == "message" || ref.Kind == "control"
}

func decodeIndexedQueue(line transcriptFileLine) (inboxQueueLine, error) {
	var q inboxQueueLine
	if line.Kind != factKinds || line.Fact != factInboxQueue {
		return q, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	err := json.Unmarshal(line.Value, &q)
	return q, err
}

func (f *TranscriptFiles) historicalWakeStats(ctx context.Context, id, source string, notBefore time.Time) (*TranscriptWake, transcriptScanStats, error) {
	wake, stats, err := f.readIndexedHistoricalWake(ctx, id, source, notBefore)
	if deliveryIndexUnwired(err) {
		return f.legacyHistoricalWakeStats(ctx, id, source, notBefore)
	}
	return wake, stats, err
}

func (f *TranscriptFiles) readIndexedHistoricalWake(ctx context.Context, id, source string, notBefore time.Time) (*TranscriptWake, transcriptScanStats, error) {
	wake, stats, err := readDeliveryIndex(ctx, f, id, "wake_by_source", transcriptIndexStrict, indexedHistoricalWake(source, notBefore))
	if deliveryIndexUnwired(err) {
		return nil, stats, err
	}
	if inboxIndexCause(err) == transcriptIndexMissing && !f.quiet {
		view, viewErr := (&Store{transcriptFiles: f}).archiveTranscriptView(seam.OpaqueID(id))
		if viewErr == nil && view.quiet {
			wake, stats, err = readDeliveryIndex(ctx, view, id, "wake_by_source", transcriptIndexStrict, indexedHistoricalWake(source, notBefore))
		} else if viewErr != nil {
			err = fmt.Errorf("%w: %v", err, viewErr)
		}
	}
	if err != nil {
		return nil, stats, &historicalWakeReadError{cause: err, phase: "scan"}
	}
	return wake, stats, nil
}

func indexedHistoricalWake(source string, notBefore time.Time) func(*deliveryIndexRead) (*TranscriptWake, error) {
	return func(r *deliveryIndexRead) (*TranscriptWake, error) {
		refs, err := indexedSourceCandidates(r, source, "")
		if err != nil {
			return nil, err
		}
		var seen string
		for i := len(refs) - 1; i >= 0; i-- {
			ref := refs[i]
			if ref.Kind != "message" || ref.Entry == seen {
				continue
			}
			seen = ref.Entry
			pub, err := readInboxPage[inboxIndexPublication](r, inboxIndexKey("publication", seam.OpaqueID(ref.Entry)))
			if err != nil {
				return nil, err
			}
			if pub.Entry == "" {
				continue
			}
			line, err := r.line(ref.Entry, ref.Ordinal)
			if err != nil {
				return nil, err
			}
			if line.Kind != "message" || line.Message == nil {
				return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			if line.Role != "user" || !notBefore.IsZero() && !line.At.IsZero() && line.At.Before(notBefore) {
				continue
			}
			for itemIndex := len(line.Message.InboxItems) - 1; itemIndex >= 0; itemIndex-- {
				item := line.Message.InboxItems[itemIndex]
				if item.SourceRef != source {
					continue
				}
				operation := item.OperationID
				if operation == "" {
					operation = seam.OpaqueID(line.Message.OperationID)
				}
				if pub.Kind == "result" && string(operation) != pub.Operation {
					return nil, fmt.Errorf("historical wake source has conflicting publication operation")
				}
				answer := &TranscriptWake{WorkOriginID: item.ItemID, OperationID: operation}
				if pub.Kind == "result" {
					result, err := r.line(pub.Entry, pub.Ordinal)
					if err != nil {
						return nil, err
					}
					var decoded seam.Result
					if result.Kind != "result" || json.Unmarshal(result.Result, &decoded) != nil {
						return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
					}
					answer.Result = &decoded
				}
				return answer, nil
			}
		}
		return nil, nil
	}
}

func indexedSourceCandidates(r *deliveryIndexRead, source string, marker seam.OpaqueID) ([]inboxIndexRef, error) {
	root, err := readInboxPage[inboxIndexRoot](r, "")
	if err != nil {
		return nil, err
	}
	if err := inboxRefusal(root.Committed); err != nil {
		return nil, err
	}
	refs, err := readInboxPage[[]inboxIndexRef](r, inboxIndexKey("source", seam.OpaqueID(source)))
	if err != nil {
		return nil, err
	}
	if marker != "" {
		other, err := readInboxPage[[]inboxIndexRef](r, inboxIndexKey("marker", marker))
		if err != nil {
			return nil, err
		}
		refs = append(refs, other...)
	}
	r.receipt.SelectedEntries = len(refs)
	slices.SortStableFunc(refs, func(a, b inboxIndexRef) int { return a.Ordinal - b.Ordinal })
	return refs, nil
}
