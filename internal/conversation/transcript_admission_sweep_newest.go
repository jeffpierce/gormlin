package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// readOpenAdmissionsNewest retrieves only the admission payloads named by the
// summary's exact set of operations with no terminal result. On plain files,
// the first matching admission is the newest one and earlier lines cannot
// change the answer.
func (f *TranscriptFiles) readOpenAdmissionsNewest(ctx context.Context, id string, open []string) (map[string]AdmissionLine, transcriptScanStats, error) {
	if transcriptEvidenceIndexReady && len(open) > 0 {
		return indexedOpenAdmissions(ctx, f, id, open)
	}
	wanted := make(map[string]bool, len(open))
	for _, operation := range open {
		wanted[operation] = true
	}
	if len(wanted) == 0 {
		return map[string]AdmissionLine{}, transcriptScanStats{}, nil
	}
	_, transcript, err := f.path(id)
	if err != nil {
		return nil, transcriptScanStats{}, err
	}
	admissions := make(map[string]AdmissionLine, len(wanted))
	// Boot recovery must tolerate a crash-torn final line to find the admission
	// that preceded it; AppendResult repairs the tail before writing the result.
	stats, err := f.scanTranscriptNewest(ctx, id, transcript, "interrupted_turn", time.Time{}, func(line transcriptFileLine, newestFirst bool) bool {
		if line.Kind == "admission" && wanted[line.OperationID] {
			if !newestFirst || admissions[line.OperationID].EntryID == "" {
				admissions[line.OperationID] = admissionEvidence(line)
			}
		}
		return !newestFirst || len(admissions) < len(wanted)
	})
	if err != nil {
		return nil, stats, fmt.Errorf("read interrupted admissions for %q: %w", id, err)
	}
	if len(admissions) != len(wanted) {
		return nil, stats, fmt.Errorf("transcript summary lists %d open admissions but only %d admission lines remain", len(wanted), len(admissions))
	}
	if stats.direction == "forward_gzip" {
		slog.Info("conversation interrupted admission scan streamed compressed transcript", "module", "conversation",
			"conversation_id", id, "reason", "gzip cannot seek newest first; requested admission records are streamed to EOF",
			"bytes_read", stats.bytes, "lines_decoded", stats.lines)
	}
	return admissions, stats, nil
}

// settleConversationAdmissionsNewest uses the summary's exact open-operation
// set, then reads only those admission records and appends their interrupted
// results.
func (f *TranscriptFiles) settleConversationAdmissionsNewest(ctx context.Context, id string, open []string, inProcess func(string) bool) (int, transcriptScanStats, error) {
	wanted := make([]string, 0, len(open))
	for _, operation := range open {
		if inProcess == nil || !inProcess(operation) {
			wanted = append(wanted, operation)
		}
	}
	if len(wanted) == 0 {
		return 0, transcriptScanStats{}, nil
	}
	admissions, stats, err := f.readOpenAdmissionsNewest(ctx, id, wanted)
	if err != nil {
		return 0, stats, err
	}
	if !transcriptEvidenceIndexReady && f.openState(id) == nil {
		path, _, pathErr := f.path(id)
		bytes := int64(0)
		if pathErr == nil {
			bytes = transcriptFileBytes(path)
		}
		slog.Info("conversation interrupted admission settlement needs whole transcript state", "module", "conversation",
			"conversation_id", id, "reason", "AppendResult checks retained entry identity and terminal projection before writing the recovery result",
			"operations", len(wanted), "transcript_bytes", bytes, "effect", "the selected recovery write opens the transcript state")
	}
	settled := 0
	for _, operation := range wanted {
		admission := admissions[operation]
		payload, payloadErr := interruptedResultPayload(id, admission, interruptedStop{})
		if payloadErr != nil {
			return settled, stats, payloadErr
		}
		if _, err = f.AppendResult(ctx, id, operation, admission.Generation, payload, nil, nil); err != nil {
			return settled, stats, err
		}
		settled++
	}
	return settled, stats, nil
}

func indexedOpenAdmissions(ctx context.Context, reader transcriptIndexReader, id string, open []string) (map[string]AdmissionLine, transcriptScanStats, error) {
	admissions := make(map[string]AdmissionLine, len(open))
	stats := transcriptScanStats{direction: "indexed"}
	err := readTranscriptEvidence(ctx, reader, id, "interrupted_turn", transcriptIndexTolerant, func(read *transcriptEvidenceRead) error {
		stats.tornTailIgnored = read.pin.Metadata().Tail.Cause == transcriptIndexTailIncomplete
		defer func() {
			stats.bytes = read.receipt.TranscriptBytesRead
			stats.lines = read.receipt.LinesDecoded
		}()
		for _, operation := range open {
			if _, exists := admissions[operation]; exists {
				continue
			}
			query := transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operation, NewestFirst: true}
			if err := read.iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
				if loc.Kind != "admission" {
					return true, nil
				}
				line, err := read.line(ctx, loc)
				if err == nil {
					admissions[operation] = admissionEvidence(line)
				}
				return false, err
			}); err != nil {
				return err
			}
			if _, found := admissions[operation]; !found {
				return fmt.Errorf("transcript summary lists an open operation with no retained admission")
			}
		}
		stats.stop = "found"
		return nil
	})
	if err != nil {
		return nil, stats, fmt.Errorf("read interrupted admissions for %q: %w", id, err)
	}
	return admissions, stats, nil
}

func admissionEvidence(line transcriptFileLine) AdmissionLine {
	admission := AdmissionLine{EntryID: line.EntryID, OperationID: line.OperationID,
		Generation: line.ConversationGeneration, Accepted: append([]byte(nil), line.Accepted...), At: line.At}
	if line.Origin != nil {
		admission.Origin = *line.Origin
	}
	return admission
}
