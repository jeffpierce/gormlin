package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readTranscriptRef resolves the newest committed message by message ID or
// terminal result by operation ID from the pinned posting index.
func (f *TranscriptFiles) readTranscriptRef(ctx context.Context, conversationID, kind, recordID string) (ref TranscriptFileRef, retErr error) {
	if f == nil {
		return TranscriptFileRef{}, &transcriptIndexError{Cause: transcriptIndexUnavailable, Err: errors.New("transcript files are not open")}
	}
	if kind != "message" && kind != "result" {
		return TranscriptFileRef{}, &transcriptIndexError{Cause: transcriptIndexUnavailable, Err: fmt.Errorf("unsupported reference kind %q", kind)}
	}
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	opts := transcriptIndexReadOptions{Caller: "read_ref", Site: "read_ref", Reason: "transcript_file_ref", ReadID: newUUID(), Requirement: transcriptIndexStrict}
	receipt := transcriptIndexReceipt{Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason, ReadID: opts.ReadID, ConversationID: conversationID, Outcome: "absent"}
	var selected TranscriptFileRef
	var generation int64
	var candidates int
	var placement string
	defer func() {
		refs := []string(nil)
		if selected.EntryID != "" {
			refs = []string{selected.EntryID}
			receipt.Outcome = "found"
		}
		if retErr != nil {
			receipt.Outcome = "refused"
			var indexErr *transcriptIndexError
			if errors.As(retErr, &indexErr) {
				receipt.Cause = indexErr.Cause
			} else if selected.EntryID == "" {
				receipt.Outcome = "absent"
			}
		}
		level := slog.LevelDebug
		if retErr != nil && receipt.Outcome == "refused" {
			level = slog.LevelWarn
		}
		slog.Default().Log(ctx, level, "conversation transcript reference read", append(receipt.logArgs(), "kind", kind, "record_id", safeLogID(seam.OpaqueID(recordID)), "refs", refs, "generation", generation, "placement", placement, "candidate_count", candidates)...)
	}()

	pin, report, err := f.acquireTranscriptIndex(ctx, conversationID, opts)
	addCommittedReport(&receipt.transcriptIndexReadReport, report)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	defer func() {
		if closeErr := pin.Close(); closeErr != nil {
			retErr = errors.Join(retErr, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("close transcript index pin: %w", closeErr)})
		}
	}()
	snapshot := pin.Metadata()
	identity := snapshot.Binding.Identity
	receipt.TranscriptID = identity.TranscriptID
	receipt.SidecarVersion = snapshot.SidecarVersion
	receipt.Sidecar = "indexed"
	receipt.CapturedEOF, receipt.PrefixBytes = snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
	receipt.TotalEntries = snapshot.Binding.LastOrdinal
	placement = identity.Placement
	if identity.ConversationID != conversationID || identity.TranscriptID == "" || identity.Placement == "" {
		return TranscriptFileRef{}, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("transcript index identity does not match requested placement")}
	}
	if snapshot.Tail.Cause != "" {
		return TranscriptFileRef{}, &transcriptIndexError{Cause: snapshot.Tail.Cause}
	}
	if snapshot.CapturedEOF != snapshot.Binding.PrefixBytes {
		return TranscriptFileRef{}, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	posting, key := transcriptIndexByMessage, recordID
	if kind == "result" {
		posting = transcriptIndexByOperation
	}
	query := transcriptIndexQuery{Posting: posting, Key: key, NewestFirst: true}
	io, err := pin.Iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
		candidates++
		if loc.Binding != snapshot.Binding {
			return false, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
		}
		if kind == "message" && (loc.Kind != "message" || loc.MessageID != recordID) ||
			kind == "result" && (loc.Kind != "result" || loc.OperationID != recordID) {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("reference posting identity mismatch")}
		}
		resolved, found, locateReport, err := pin.Locate(ctx, loc.EntryID)
		addCommittedReport(&receipt.transcriptIndexReadReport, locateReport)
		if err != nil {
			return false, err
		}
		if !found || resolved != loc {
			return false, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("reference posting moved from its pinned location")}
		}
		if kind == "message" {
			publication, membershipReport, err := transcriptIndexCommittedMembership(ctx, pin, loc)
			addCommittedReport(&receipt.transcriptIndexReadReport, membershipReport)
			if err != nil {
				return false, err
			}
			if publication == 0 {
				return true, nil
			}
		}
		line, report, err := pin.ReadLine(ctx, loc)
		addCommittedReport(&receipt.transcriptIndexReadReport, report)
		if err != nil {
			return false, err
		}
		if line.EntryID != loc.EntryID || line.Kind != kind || line.ConversationGeneration != loc.Generation ||
			(kind == "message" && (line.Message == nil || line.Message.MessageID != recordID)) ||
			(kind == "result" && line.OperationID != recordID) {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("reference line identity mismatch")}
		}
		selected = transcriptRef(line)
		generation = loc.Generation
		return false, nil
	})
	addCommittedReport(&receipt.transcriptIndexReadReport, io)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	if selected.EntryID == "" {
		return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: no %s line %q in conversation %s", kind, recordID, conversationID)
	}
	return selected, nil
}
