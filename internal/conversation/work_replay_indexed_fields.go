package conversation

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
)

// indexedWorkField verifies the complete located record without retaining it,
// then decodes only a bounded requested field. Locators are meaningful only
// for the exact pin that issued them.
func indexedWorkField(ctx context.Context, read *transcriptEvidenceRead, loc transcriptIndexLocator, path []string, limit int64) ([]byte, error) {
	pin, ok := read.pin.(*transcriptSidecarPin)
	if !ok || loc.Binding != pin.Metadata().Binding || len(path) == 0 {
		return nil, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	if loc.Size < 2 || loc.Size > int64(^uint64(0)>>1)-loc.Offset {
		return nil, &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("invalid work replay locator extent")}
	}
	section := io.NewSectionReader(pin.file, loc.Offset, loc.Size)
	hash := sha256.New()
	n, err := io.CopyN(hash, section, loc.Size)
	read.receipt.TranscriptBytesRead += n
	if err != nil || n != loc.Size {
		return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	if digest != loc.SHA256 {
		return nil, &transcriptIndexError{Cause: transcriptIndexChecksumMismatch}
	}
	root, err := replayJSONFields(ctx, io.NewSectionReader(pin.file, loc.Offset, loc.Size-1), "version", "entry_id", "kind", "conversation_id", "transcript_id", "operation_id", "at", path[0])
	if err != nil {
		return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	var version int
	var entry, kind, conversation, transcript, operation string
	for _, field := range []struct {
		span replayJSONSpan
		out  any
	}{
		{root["version"], &version}, {root["entry_id"], &entry}, {root["kind"], &kind},
		{root["conversation_id"], &conversation}, {root["transcript_id"], &transcript}, {root["operation_id"], &operation},
	} {
		if err := replayField(pin.file, absoluteReplaySpan(field.span, loc.Offset), field.out, 64<<10); err != nil {
			return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
		}
	}
	identity := loc.Binding.Identity
	if version != transcriptFileVersion || entry != loc.EntryID || kind != loc.Kind || conversation != identity.ConversationID || transcript != identity.TranscriptID || operation != loc.OperationID {
		return nil, &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("work replay locator identity differs")}
	}
	span := absoluteReplaySpan(root[path[0]], loc.Offset)
	for _, key := range path[1:] {
		fields, err := replayJSONFields(ctx, io.NewSectionReader(pin.file, span.start, span.end-span.start), key)
		if err != nil {
			return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
		}
		span = absoluteReplaySpan(fields[key], span.start)
	}
	if span.end <= span.start {
		return nil, errors.New("work replay: selected field is absent")
	}
	if span.end-span.start > limit {
		return nil, fmt.Errorf("work replay: selected field exceeds its %d byte bound", limit)
	}
	out := make([]byte, span.end-span.start)
	readN, err := pin.file.ReadAt(out, span.start)
	read.receipt.TranscriptBytesRead += int64(readN)
	if err != nil && err != io.EOF || readN != len(out) {
		return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	read.receipt.TranscriptBytesDecoded += int64(readN)
	return out, nil
}

func absoluteReplaySpan(span replayJSONSpan, offset int64) replayJSONSpan {
	if span.end > span.start {
		span.start += offset
		span.end += offset
	}
	return span
}
