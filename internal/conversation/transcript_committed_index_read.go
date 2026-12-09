package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type committedIndexRead struct {
	pin                                           transcriptIndexPin
	root                                          committedIndexRoot
	report                                        transcriptIndexReceipt
	floor, first, last, decodedFirst, decodedLast int64
	bodyBytes                                     int64
}

func readCommittedIndex(ctx context.Context, reader transcriptIndexReader, id, site string, floor int64,
	read func(*committedIndexRead) error) (err error) {
	began := time.Now()
	opts := transcriptIndexReadOptions{
		Caller: site, Site: site, Reason: "committed_projection", ReadID: string(seam.NewOpaqueID()),
		Requirement: transcriptIndexTolerant, Unsampled: true,
	}
	pin, report, err := reader.acquireTranscriptIndex(ctx, id, opts)
	r := committedIndexRead{pin: pin, floor: floor, report: transcriptIndexReceipt{
		Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason, ReadID: opts.ReadID,
		ConversationID: id, transcriptIndexReadReport: report,
	}}
	defer func() {
		if pin != nil {
			err = errors.Join(err, pin.Close())
		}
		r.log(ctx, began, err)
	}()
	if err != nil {
		return err
	}
	snapshot := pin.Metadata()
	r.report.TranscriptID = snapshot.Binding.Identity.TranscriptID
	r.report.SidecarVersion = snapshot.SidecarVersion
	r.report.Sidecar = "qualified"
	r.report.CapturedEOF, r.report.PrefixBytes = snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
	if err := readCommittedPage(ctx, pin, "", &r.root, true, &r.report.transcriptIndexReadReport); err != nil {
		return err
	}
	if err := r.root.refusal(); err != nil {
		return err
	}
	if r.root.Head.HeadID == "" {
		return &NotFoundError{ConversationID: id}
	}
	if r.root.Head.Generation != int64(r.root.Pairs) || r.root.Pairs < 0 {
		return badCommittedPage("")
	}
	r.report.TotalEntries = 2 * r.root.Pairs
	return read(&r)
}

func (r *committedIndexRead) log(ctx context.Context, began time.Time, err error) {
	r.report.Elapsed, r.report.Outcome = time.Since(began), "ok"
	level := slog.LevelInfo
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		r.report.Outcome, r.report.Cause = "cancelled", "cancelled"
	} else if err != nil {
		r.report.Outcome = "refused"
		r.report.Cause = transcriptIndexEvidenceUnreadable
		var indexErr *transcriptIndexError
		if errors.As(err, &indexErr) {
			r.report.Cause = indexErr.Cause
		}
		level = slog.LevelWarn
		if isConversationMissing(err) {
			r.report.Cause = transcriptIndexMissing
		}
		if committedIndexUnwired(err) || isConversationMissing(err) {
			level = slog.LevelDebug
		}
	}
	args := append(r.report.logArgs(), "floor_generation", r.floor, "requested_first_generation", r.first,
		"requested_last_generation", r.last, "decoded_first_generation", r.decodedFirst,
		"decoded_last_generation", r.decodedLast, "selected_body_bytes", r.bodyBytes,
		"fold_refusal_ordinal", r.root.Refusal.Ordinal)
	slog.Default().Log(ctx, level, transcriptIndexReadMessage, args...)
}

// The contract branch supplies a typed stub. The join removes this
// compatibility path when it installs the real acquisition implementation.
func committedIndexUnwired(err error) bool {
	var indexErr *transcriptIndexError
	return errors.As(err, &indexErr) && indexErr.Cause == transcriptIndexUnavailable
}

func (r *committedIndexRead) message(ctx context.Context, entryID, role string) (Message, error) {
	if entryID == "" {
		return Message{}, nil
	}
	r.report.SelectedEntries++
	report := &r.report.transcriptIndexReadReport
	loc, found, stats, err := r.pin.Locate(ctx, entryID)
	addCommittedReport(report, stats)
	if err != nil {
		return Message{}, err
	}
	if !found || loc.Kind != "message" || loc.Role != role {
		return Message{}, badCommittedPage("message reference")
	}
	line, stats, err := r.pin.ReadLine(ctx, loc)
	addCommittedReport(report, stats)
	if err != nil {
		return Message{}, err
	}
	if line.Message == nil {
		return Message{}, badCommittedPage("message reference")
	}
	if r.decodedFirst == 0 || loc.Generation < r.decodedFirst {
		r.decodedFirst = loc.Generation
	}
	r.decodedLast = max(r.decodedLast, loc.Generation)
	r.bodyBytes += stats.TranscriptBytesDecoded
	return sharedMessage(line.Message), nil
}

func (r *committedIndexRead) rangeMessages(ctx context.Context, first, last int64, consume func(Head, []Message) error) error {
	r.first, r.last = first, last
	last = min(last, r.root.Head.Generation)
	// One pair at a time bounds the canonical decode working set. The
	// consumer can serialize this pair before requesting the next one.
	for g := first; g <= last; g++ {
		var pair committedIndexPair
		if err := readCommittedPage(ctx, r.pin, committedPairKey(g), &pair, true, &r.report.transcriptIndexReadReport); err != nil {
			return err
		}
		if pair.Head.Generation != g || pair.User == "" || pair.Assistant == "" {
			return badCommittedPage(committedPairKey(g))
		}
		user, err := r.message(ctx, pair.User, "user")
		if err != nil {
			return err
		}
		assistant, err := r.message(ctx, pair.Assistant, "assistant")
		if err != nil {
			return err
		}
		if user.Generation != g || assistant.Generation != g {
			return badCommittedPage(committedPairKey(g))
		}
		if err := consume(r.root.Head, []Message{user, assistant}); err != nil {
			return err
		}
	}
	return nil
}

func (f *TranscriptFiles) indexedMessagesAfter(ctx context.Context, id, site string, floor int64) (head Head, messages []Message, total int, err error) {
	err = readCommittedIndex(ctx, f, id, site, floor, func(r *committedIndexRead) error {
		head, total = r.root.Head, r.report.TotalEntries
		first := max(1, min(floor, head.Generation))
		return r.rangeMessages(ctx, first, head.Generation, func(_ Head, pair []Message) error {
			messages = append(messages, pair...)
			return nil
		})
	})
	return
}

func (f *TranscriptFiles) indexedOperationMessages(ctx context.Context, id, operation, site string, completedOnly bool) (pair [2]Message, err error) {
	err = readCommittedIndex(ctx, f, id, site, 0, func(r *committedIndexRead) error {
		var refs committedIndexOperation
		if err := readCommittedPage(ctx, r.pin, "op/"+operation, &refs, false, &r.report.transcriptIndexReadReport); err != nil {
			return err
		}
		if completedOnly {
			refs.User, refs.Assistant = "", refs.Completed
		}
		var err error
		pair[0], err = r.message(ctx, refs.User, "user")
		if err != nil {
			return err
		}
		pair[1], err = r.message(ctx, refs.Assistant, "assistant")
		return err
	})
	return
}

// LoadTranscriptRange reads only the missing generations of an existing
// dispatch snapshot. Refuse a changed head before any selected body read.
func (s *Store) LoadTranscriptRange(ctx context.Context, expected seam.Conversation, first, last int) (entries []seam.TranscriptEntry, err error) {
	if first < 1 || last < first || last > expected.Generation || s.transcriptFiles == nil {
		return nil, fmt.Errorf("invalid or unavailable committed transcript range")
	}
	err = readCommittedIndex(ctx, s.transcriptFiles, string(expected.ConversationID), "dispatch_history_fill", 0, func(r *committedIndexRead) error {
		if r.root.Head.HeadID != string(expected.HeadID) || r.root.Head.Generation != int64(expected.Generation) {
			return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
		}
		return r.rangeMessages(ctx, int64(first), int64(last), func(_ Head, pair []Message) error {
			result, err := transcriptToSeam(Transcript{Messages: pair})
			entries = append(entries, result.Entries...)
			return err
		})
	})
	if committedIndexUnwired(err) {
		return s.legacyTranscriptRange(ctx, expected, first, last)
	}
	return
}

func (s *Store) legacyTranscriptRange(ctx context.Context, expected seam.Conversation, first, last int) ([]seam.TranscriptEntry, error) {
	head, messages, _, err := s.transcriptFiles.legacyCommittedMessagesAfter(ctx, string(expected.ConversationID),
		true, "dispatch_history_fill_legacy", int64(first), int64(last), string(expected.HeadID))
	if err != nil {
		return nil, err
	}
	if head.Generation != int64(expected.Generation) {
		return nil, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	out, err := transcriptToSeam(Transcript{Messages: messages})
	return out.Entries, err
}

func (s *Store) loadIndexedTranscript(ctx context.Context, id seam.OpaqueID, floor int, site string, mode seam.ExecutionMode, metadataOnly bool) (seam.Transcript, error) {
	out := seam.Transcript{Entries: make([]seam.TranscriptEntry, 0), HistoryFloor: floor}
	var head Head
	err := readCommittedIndex(ctx, s.transcriptFiles, string(id), site, int64(floor), func(r *committedIndexRead) error {
		head = r.root.Head
		if metadataOnly {
			return nil
		}
		first := max(1, min(int64(floor), head.Generation))
		return r.rangeMessages(ctx, first, head.Generation, func(_ Head, pair []Message) error {
			part, err := transcriptToSeam(Transcript{Messages: pair})
			out.Entries = append(out.Entries, part.Entries...)
			return err
		})
	})
	if err != nil {
		return seam.Transcript{}, err
	}
	if mode == seam.ExecutionModeOrdinary {
		meta, err := transcriptOf(ctx, s.transcriptFiles, string(id), head, nil)
		if err != nil {
			return seam.Transcript{}, err
		}
		returned, err := transcriptToSeam(meta)
		out.Conversation = returned.Conversation
		return out, err
	}
	meta, err := s.transcriptDispatchMetadata(ctx, id, head)
	if err != nil {
		return seam.Transcript{}, err
	}
	out.Conversation, out.Continuation, out.Recovery = meta.Conversation, meta.Continuation, meta.Recovery
	return out, nil
}

func (s *Store) transcriptDispatchMetadata(ctx context.Context, id seam.OpaqueID, head Head) (seam.Transcript, error) {
	t, err := transcriptOf(ctx, s.transcriptFiles, string(id), head, nil)
	if err != nil {
		return seam.Transcript{}, err
	}
	t.Continuation, err = readContinuation(ctx, s.transcriptFiles, string(id), head.HeadID, head.Generation)
	if err != nil {
		return seam.Transcript{}, fmt.Errorf("load continuation evidence: %w", err)
	}
	return transcriptToSeam(t)
}

// LoadTranscriptMetadata qualifies native continuation for idle estimates
// without opening committed message bodies.
func (s *Store) LoadTranscriptMetadata(ctx context.Context, id seam.OpaqueID) (seam.Transcript, error) {
	if s.transcriptFiles == nil {
		return s.LoadTranscript(ctx, id)
	}
	out, err := s.loadIndexedTranscript(ctx, id, 0, "native_history_metadata", seam.ExecutionModeNativeAgent, true)
	if !committedIndexUnwired(err) {
		return out, err
	}
	head, err := transcriptHead(ctx, s.transcriptFiles, string(id))
	if err != nil {
		return seam.Transcript{}, err
	}
	return s.transcriptDispatchMetadata(ctx, id, head)
}
