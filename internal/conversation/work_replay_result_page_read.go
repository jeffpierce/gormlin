package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) scanResultPageConversation(ctx context.Context, conversation, origin seam.OpaqueID, producer seam.WorkProducerIdentity, originOperation seam.OpaqueID, inScope bool, visit func(retainedWorkResultSource) error) (err error) {
	files, err := s.archiveFiles()
	if err != nil {
		return err
	}
	files, err = indexedResultFiles(files, string(conversation))
	if err != nil {
		return err
	}
	started := time.Now()
	opts := transcriptIndexReadOptions{Caller: "work_replay_result_page", Site: "work_replay_result_page", Reason: "result_page", ReadID: string(seam.NewOpaqueID()), Requirement: transcriptIndexStrict}
	receipt := transcriptIndexReceipt{Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason, ReadID: opts.ReadID, ConversationID: string(conversation), Sidecar: "unreported"}
	var pin transcriptIndexPin
	var candidates int
	var qualifiedCommands, commandsWithoutResult int
	defer func() {
		if pin != nil {
			if closeErr := pin.Close(); closeErr != nil {
				err = errors.Join(err, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: closeErr})
			}
		}
		receipt.Elapsed = time.Since(started)
		receipt.Outcome = "qualified"
		if err != nil {
			receipt.Outcome = "refused"
			receipt.Cause = transcriptIndexEvidenceUnreadable
			var indexed *transcriptIndexError
			if errors.As(err, &indexed) {
				receipt.Cause = indexed.Cause
			}
			slog.WarnContext(ctx, "work replay result page refused", append(receipt.logArgs(), "page_cut", receipt.PrefixBytes,
				"page_candidates", candidates, "qualified_commands", qualifiedCommands, "commands_without_result", commandsWithoutResult)...)
			return
		}
		slog.DebugContext(ctx, "work replay result page", append(receipt.logArgs(), "page_cut", receipt.PrefixBytes,
			"page_candidates", candidates, "qualified_commands", qualifiedCommands, "commands_without_result", commandsWithoutResult)...)
	}()

	var acquire transcriptIndexReadReport
	pin, acquire, err = files.acquireTranscriptIndex(ctx, string(conversation), opts)
	addWorkResultPageReport(&receipt, acquire)
	if err != nil {
		return err
	}
	snapshot := pin.Metadata()
	receipt.TranscriptID = snapshot.Binding.Identity.TranscriptID
	receipt.SidecarVersion, receipt.CapturedEOF, receipt.PrefixBytes = snapshot.SidecarVersion, snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
	receipt.TotalEntries = snapshot.Binding.LastOrdinal
	if snapshot.Tail.Cause != "" {
		return &transcriptIndexError{Cause: snapshot.Tail.Cause}
	}
	if snapshot.CapturedEOF != snapshot.Binding.PrefixBytes {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, report, pageErr := pin.ReadSectionPage(ctx, transcriptIndexEvidenceSection, ""); pageErr != nil {
		addWorkResultPageReport(&receipt, report)
		return pageErr
	} else {
		addWorkResultPageReport(&receipt, report)
	}

	unknown := false
	report, err := pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceUnknownOrigin, Limit: 1}, func(transcriptIndexLocator) (bool, error) {
		unknown = true
		return false, nil
	})
	addWorkResultPageReport(&receipt, report)
	if err != nil {
		return err
	}
	if unknown && inScope {
		return fmt.Errorf("work result: legacy admission origin is unavailable")
	}

	report, err = pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin(origin)}, func(loc transcriptIndexLocator) (bool, error) {
		line, readReport, readErr := pin.ReadLine(ctx, loc)
		addWorkResultPageReport(&receipt, readReport)
		if readErr != nil {
			return false, readErr
		}
		if line.Kind != "admission" || line.Origin == nil || line.Origin.Work == nil || line.Origin.Work.WorkOriginID != origin {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("work origin posting differs from admission")}
		}
		if !inScope || line.WorkReplay == nil {
			return false, fmt.Errorf("work result: child admission lineage is unavailable")
		}
		if err := validateWorkReplayLine(line); err != nil {
			return false, err
		}
		if line.Origin.Work.Producer != producer || line.Origin.Work.OriginKind != "child" || line.Origin.Work.OriginOperationID != originOperation {
			return false, fmt.Errorf("work result: retained child producer identity differs")
		}
		qualified, qualifyErr := s.scanRetainedWorkCommand(ctx, line.WorkReplay.Command.CommandID)
		if qualifyErr != nil {
			return false, qualifyErr
		}
		if !qualified.Found || qualified.Legacy || qualified.Decision != nil || qualified.ConversationID != conversation {
			return false, fmt.Errorf("work result: retained command is ambiguous")
		}
		qualifiedCommands++
		var accepted seam.Accepted
		if err := json.Unmarshal(line.Accepted, &accepted); err != nil || accepted.CommandID != line.WorkReplay.Command.CommandID {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("retained work admission identity differs from its command posting")}
		}
		resultLoc, found, locateReport, locateErr := pin.Locate(ctx, resultEntryID(string(conversation), string(accepted.OperationID), int64(accepted.ExpectedConversationGeneration)))
		addWorkResultPageReport(&receipt, locateReport)
		if locateErr != nil {
			return false, locateErr
		}
		if !found {
			commandsWithoutResult++
			return true, nil
		}
		if resultLoc.Kind != "result" || resultLoc.OperationID != string(accepted.OperationID) || resultLoc.Generation != int64(accepted.ExpectedConversationGeneration) {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("retained terminal result is missing or differs")}
		}
		if err := verifyIndexedResultRecord(ctx, &receipt, pin, resultLoc, string(conversation), accepted.OperationID); err != nil {
			return false, err
		}
		source := seam.ChildOutcomeSource{Key: childSourceProvider + ":" + string(accepted.ReceiptID), Source: seam.ChildResultSource{Kind: childSourceProvider, OperationID: accepted.OperationID, ReceiptID: accepted.ReceiptID}}
		candidates++
		return true, visit(retainedWorkResultSource{Source: source, CommandID: line.WorkReplay.Command.CommandID})
	})
	addWorkResultPageReport(&receipt, report)
	return err
}

func verifyIndexedResultRecord(ctx context.Context, receipt *transcriptIndexReceipt, pin transcriptIndexPin, loc transcriptIndexLocator, conversation string, operation seam.OpaqueID) error {
	sidecar, ok := pin.(*transcriptSidecarPin)
	if !ok || loc.Kind != "result" || loc.OperationID != string(operation) || loc.Size < 2 {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	section := io.NewSectionReader(sidecar.file, loc.Offset, loc.Size-1)
	digest := sha256.New()
	counted := &workResultPageCountReader{Reader: io.TeeReader(section, digest)}
	fields, err := replayJSONFields(ctx, counted, "version", "entry_id", "kind", "conversation_id", "transcript_id", "operation_id", "conversation_generation", "result")
	receipt.TranscriptBytesRead += counted.n
	receipt.TranscriptBytesDecoded += counted.n
	if err != nil {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	var newline [1]byte
	n, readErr := sidecar.file.ReadAt(newline[:], loc.Offset+loc.Size-1)
	if n == 1 {
		digest.Write(newline[:])
	}
	if readErr != nil || n != 1 || newline[0] != '\n' {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: io.ErrUnexpectedEOF}
	}
	receipt.TranscriptBytesRead++
	receipt.TranscriptBytesDecoded++
	copyDigest := digest.Sum(nil)
	if !equalWorkResultDigest(copyDigest, loc.SHA256[:]) {
		return &transcriptIndexError{Cause: transcriptIndexChecksumMismatch}
	}
	if counted.n+1 != loc.Size {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("result line extent differs from index")}
	}
	var version int
	var entry, kind, savedConversation, transcript, savedOperation string
	var generation int64
	for _, field := range []struct {
		key string
		out any
	}{{"version", &version}, {"entry_id", &entry}, {"kind", &kind}, {"conversation_id", &savedConversation}, {"transcript_id", &transcript}, {"operation_id", &savedOperation}, {"conversation_generation", &generation}} {
		read, err := readWorkResultPageField(sidecar.file, loc, fields[field.key], field.out, 64<<10)
		receipt.TranscriptBytesRead += read
		receipt.TranscriptBytesDecoded += read
		if err != nil {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
		}
	}
	identity := loc.Binding.Identity
	if version != transcriptFileVersion || entry != loc.EntryID || kind != "result" || savedConversation != conversation || transcript != identity.TranscriptID || savedOperation != string(operation) || generation != loc.Generation || fields["result"].end <= fields["result"].start {
		return &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("result line identity differs from pin")}
	}
	return nil
}

type workResultPageCountReader struct {
	Reader io.Reader
	n      int64
}

func (r *workResultPageCountReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n += int64(n)
	return n, err
}

func readWorkResultPageField(file *os.File, loc transcriptIndexLocator, span replayJSONSpan, out any, maxBytes int64) (int64, error) {
	if span.end <= span.start || span.end-span.start > maxBytes {
		return 0, errors.New("indexed result identity field is absent or too large")
	}
	raw := make([]byte, span.end-span.start)
	n, err := file.ReadAt(raw, loc.Offset+span.start)
	if err != nil && err != io.EOF || n != len(raw) {
		return int64(n), io.ErrUnexpectedEOF
	}
	return int64(n), json.Unmarshal(raw, out)
}

func equalWorkResultDigest(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func addWorkResultPageReport(receipt *transcriptIndexReceipt, report transcriptIndexReadReport) {
	receipt.TranscriptBytesRead += report.TranscriptBytesRead
	receipt.TranscriptBytesDecoded += report.TranscriptBytesDecoded
	receipt.LinesDecoded += report.LinesDecoded
	receipt.MetadataBytesRead += report.MetadataBytesRead
	receipt.AnchorBytes += report.AnchorBytes
	receipt.SuffixBytes += report.SuffixBytes
	receipt.CompressedBytesRead += report.CompressedBytesRead
	receipt.ExpandedBytes += report.ExpandedBytes
	receipt.StateWait += report.StateWait
	receipt.StateHold += report.StateHold
	receipt.CommitWait += report.CommitWait
	receipt.CommitHold += report.CommitHold
	receipt.RebuildWait += report.RebuildWait
}

func indexedResultFiles(files *TranscriptFiles, conversation string) (*TranscriptFiles, error) {
	active, _, err := files.path(conversation)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(active); err == nil {
		return files, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	archived, err := files.archivePath(conversation)
	if err != nil {
		return nil, err
	}
	plain, gz, err := archivedForms(archived)
	if err != nil {
		return nil, err
	}
	if !plain && !gz {
		return nil, &transcriptIndexError{Cause: transcriptIndexMissing}
	}
	return files.archiveView()
}
