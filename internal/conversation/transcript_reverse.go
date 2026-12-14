package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const transcriptReadChunk = 4 << 20

type transcriptScanStats struct {
	chunks, bytes, lines int64
	tornTailIgnored      bool
	direction, stop      string
}

// A scan keeps one opened snapshot even if its file moves during the read.
// Both active and archived transcripts stop at the next context floor.
func (f *TranscriptFiles) scanTranscriptNewest(ctx context.Context, id, transcript, sourceRef string, notBefore time.Time, visit func(transcriptFileLine) bool, strictTail ...bool) (stats transcriptScanStats, err error) {
	strict := len(strictTail) > 0 && strictTail[0]
	stats = transcriptScanStats{direction: "backward"}
	started := time.Now()
	defer func() {
		if err != nil || stats.stop == "" {
			stats.stop = "error"
		}
		slog.Default().Debug("conversation historical transcript scan", "module", "conversation", "conversation_id", id,
			"source_ref", sourceRef, "chunks", stats.chunks, "bytes_read", stats.bytes, "lines_decoded", stats.lines,
			"direction", stats.direction, "stop_reason", stats.stop, "torn_tail_ignored", stats.tornTailIgnored,
			"elapsed_ms", time.Since(started).Milliseconds())
	}()
	path, _, err := f.path(id)
	if err != nil {
		return stats, err
	}
	if !notBefore.IsZero() && isArchiveRoot(archiveRootOf(filepath.Dir(path))) {
		skipped, skipErr := skipGzipArchiveBeforeBound(path, sourceRef, notBefore)
		if skipErr != nil {
			return stats, skipErr
		}
		if skipped {
			stats.stop = "archive_older_than_bound"
			return stats, nil
		}
	}
	file, err := openTranscriptBody(path)
	if errors.Is(err, os.ErrNotExist) {
		archive, pathErr := f.archivePath(id)
		if pathErr != nil {
			return stats, pathErr
		}
		skipped, skipErr := skipGzipArchiveBeforeBound(archive, sourceRef, notBefore)
		if skipErr != nil {
			return stats, skipErr
		}
		if skipped {
			stats.stop = "archive_older_than_bound"
			return stats, nil
		}
		file, err = openTranscriptBody(archive)
	}
	if err != nil {
		return stats, fmt.Errorf("open historical transcript %q: %w", transcript, err)
	}
	defer file.Close()
	cursor := file.backward(0)
	if strict && file.size > 0 {
		var tail [1]byte
		n, err := file.ReadAt(tail[:], file.size-1)
		stats.chunks++
		stats.bytes += int64(n)
		if err = transcriptReadAtError(n, 1, err); err != nil {
			return stats, err
		}
		if tail[0] != '\n' {
			return stats, fmt.Errorf("conversation transcript %q has an incomplete final line at byte offset %d: %w", transcript, file.size, io.ErrUnexpectedEOF)
		}
		cursor.pos--
		cursor.trim = false
	}
	var floor int64
	decode := func(raw []byte, off int64) bool {
		line, decodeErr := decodeTranscriptLine(raw, -int(off)-1, id, transcript)
		if decodeErr != nil {
			logUnreadableLine(id, sourceRef, decodeErr)
			return true
		}
		line.offset = off
		if floor > 0 && line.Kind == "message" && line.ConversationGeneration < floor {
			stats.stop = "context_floor"
			return false
		}
		if floor == 0 && line.Kind == factKinds {
			floor = floorOfFact(line)
		}
		if !notBefore.IsZero() && !line.At.IsZero() && line.At.Before(notBefore) {
			logTranscriptScanBound(sourceRef, line.At, notBefore, stats.direction)
			stats.stop = "time_bound"
			return false
		}
		stats.lines++
		return visit(line)
	}
	for cursor.pos > 0 {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		more, err := cursor.step(transcriptReadChunk, &stats, decode)
		if err != nil {
			return stats, err
		}
		if !more {
			if stats.stop == "" {
				stats.stop = "visitor"
			}
			return stats, nil
		}
	}
	stats.stop = "start"
	return stats, nil
}
