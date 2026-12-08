package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openReplayFile remains for replay readers that have not yet migrated to
// indexed payload reads. New archived replay reads should use
// readPinnedWorkReplayPayload instead of expanding and scanning the archive.
func openReplayFile(path string) (*os.File, error) {
	if isGzipPath(path) {
		expanded, err := expandedTranscript(path)
		if err != nil {
			return nil, err
		}
		path = expanded
	}
	return os.Open(path)
}

// readPinnedWorkReplayPayload reads exactly one located record through the
// seekable backing owned by pin. Locate/ReadLine validate the locator against
// that immutable pin; no archive prefix or unrelated record is decoded here.
// The caller owns pin and must close it after all selected payloads are read.
func readPinnedWorkReplayPayload(ctx context.Context, pin transcriptIndexPin, locator transcriptIndexLocator) (transcriptFileLine, error) {
	var line transcriptFileLine
	if pin == nil {
		return line, logWorkReplayPayloadRefusal(ctx, &transcriptIndexError{Cause: transcriptIndexUnavailable, Err: errors.New("missing transcript pin")}, transcriptIndexReadReport{})
	}
	meta := pin.Metadata()
	if meta.Binding.Identity.Representation != "gzip" {
		return line, logWorkReplayPayloadRefusal(ctx, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("selected replay payload is not from a gzip pin")}, transcriptIndexReadReport{})
	}
	if meta.Tail.Cause != "" {
		return line, logWorkReplayPayloadRefusal(ctx, &transcriptIndexError{Cause: meta.Tail.Cause}, transcriptIndexReadReport{})
	}
	if meta.CapturedEOF != meta.Binding.PrefixBytes {
		return line, logWorkReplayPayloadRefusal(ctx, &transcriptIndexError{Cause: transcriptIndexTailIncomplete, Err: errors.New("gzip replay pin does not cover a clean EOF")}, transcriptIndexReadReport{})
	}
	line, report, err := pin.ReadLine(ctx, locator)
	if err == nil && (report.LinesDecoded != 1 || report.TranscriptBytesDecoded != locator.Size ||
		line.EntryID != locator.EntryID || line.Kind != locator.Kind) {
		err = &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("selected replay payload differs from its locator")}
	}
	if err != nil {
		return transcriptFileLine{}, logWorkReplayPayloadRefusal(ctx, err, report)
	}
	slog.DebugContext(ctx, "conversation work replay gzip payload read",
		"module", string(seam.ModuleConversation), "conversation_id", meta.Binding.Identity.ConversationID,
		"transcript_id", meta.Binding.Identity.TranscriptID, "entry_id", locator.EntryID,
		"physical_bytes_read", report.TranscriptBytesRead, "compressed_bytes_read", report.CompressedBytesRead,
		"decoded_selected_bytes", report.TranscriptBytesDecoded, "lines_decoded", report.LinesDecoded,
		"outcome", "selected", "cause", "")
	return line, nil
}

func logWorkReplayPayloadRefusal(ctx context.Context, err error, report transcriptIndexReadReport) error {
	cause := transcriptIndexEvidenceUnreadable
	var typed *transcriptIndexError
	if errors.As(err, &typed) {
		cause = typed.Cause
	}
	slog.WarnContext(ctx, "conversation work replay gzip payload refused",
		"module", string(seam.ModuleConversation), "physical_bytes_read", report.TranscriptBytesRead,
		"compressed_bytes_read", report.CompressedBytesRead, "decoded_selected_bytes", report.TranscriptBytesDecoded,
		"lines_decoded", report.LinesDecoded, "outcome", "refused", "cause", string(cause))
	return fmt.Errorf("work replay: selected gzip payload refused (%s): %w", cause, err)
}
