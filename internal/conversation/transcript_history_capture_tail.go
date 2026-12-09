package conversation

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

func openHistoryIndex(ctx context.Context, source transcriptIndexReader, id, site, reason string, requirement transcriptIndexRequirement) (*historyIndexRead, func(*error, historyCursor), error) {
	began := time.Now()
	options := transcriptIndexReadOptions{Caller: "operator_history", Site: site, Reason: reason, ReadID: newUUID(), Requirement: requirement, Unsampled: true}
	pin, report, err := source.acquireTranscriptIndex(ctx, id, options)
	read := &historyIndexRead{pin: pin, pages: make(map[string][]historyIndexGroup), pairPages: make(map[string][]int), readID: options.ReadID}
	read.add(report)
	if pin != nil {
		read.snapshot = pin.Metadata()
		read.report.TotalEntries = read.snapshot.Binding.LastOrdinal
	}
	finish := func(result *error, cursor historyCursor) {
		if pin != nil {
			*result = errors.Join(*result, pin.Close())
		}
		r := transcriptIndexReceipt{Caller: options.Caller, Site: site, Reason: reason, ReadID: options.ReadID,
			Outcome: "served", ConversationID: id, TranscriptID: read.snapshot.Binding.Identity.TranscriptID,
			SidecarVersion: read.snapshot.SidecarVersion, CapturedEOF: read.snapshot.CapturedEOF,
			PrefixBytes: read.snapshot.Binding.PrefixBytes, Sidecar: "qualified", Elapsed: time.Since(began),
			transcriptIndexReadReport: read.report}
		if pin == nil {
			r.Sidecar = "unavailable"
		}
		read.elapsed = r.Elapsed
		if *result != nil {
			r.Outcome = "refused"
			var indexErr *transcriptIndexError
			switch {
			case errors.As(*result, &indexErr):
				r.Cause = indexErr.Cause
			case errors.Is(*result, context.Canceled), errors.Is(*result, context.DeadlineExceeded):
				r.Cause = "cancelled"
			default:
				r.Cause = "history_read_refused"
			}
		}
		slog.InfoContext(ctx, transcriptIndexReadMessage, append(r.logArgs(), "receipt", true,
			"snapshot_line", cursor.SnapshotLine, "before_line", cursor.BeforeLine)...)
	}
	if err == nil {
		err = read.section(ctx, "", &read.root)
	}
	if err == nil && read.root.Refusal.Cause != "" {
		err = &transcriptIndexError{Cause: read.root.Refusal.Cause}
	}
	return read, finish, err
}

func (r *historyIndexRead) stats() historyReadStats {
	return historyReadStats{source: "sidecar", ms: r.elapsed.Milliseconds(),
		fileBytes: r.snapshot.Binding.PrefixBytes, fileLines: r.snapshot.Binding.LastOrdinal,
		decodedLines: int(r.report.LinesDecoded), decodedBytes: r.report.TranscriptBytesDecoded}
}
