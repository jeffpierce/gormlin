package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

const transcriptReadChunk = 4 << 20

type transcriptScanStats struct {
	chunks, bytes, lines int64
	lockHold             time.Duration
	direction, stop      string
}

// scanTranscriptNewest reads a stable opened file snapshot without parsing it
// into the transcript cache. Plain JSONL is walked backward; gzip archives are
// streamed forward because their representation cannot seek by decompressed
// offset. The visitor returns false when it has enough evidence.
func (f *TranscriptFiles) scanTranscriptNewest(ctx context.Context, id, transcript, sourceRef string, notBefore time.Time, visit func(transcriptFileLine, bool) bool) (stats transcriptScanStats, err error) {
	stats = transcriptScanStats{direction: "backward"}
	started := time.Now()
	defer func() {
		if err != nil || stats.stop == "" {
			stats.stop = "error"
		}
		slog.Default().Debug("conversation historical transcript scan", "module", "conversation", "conversation_id", id,
			"source_ref", sourceRef, "chunks", stats.chunks, "bytes_read", stats.bytes, "lines_decoded", stats.lines,
			"direction", stats.direction, "stop_reason", stats.stop, "lock_hold_ms", stats.lockHold.Milliseconds(),
			"elapsed_ms", time.Since(started).Milliseconds())
	}()
	unlock := f.lockConv(id, "historical_wake_chunk")
	openedAt := time.Now()
	path, _, err := f.path(id)
	if err != nil {
		unlock()
		return stats, err
	}
	file, compressed, err := openTranscriptScanStream(path)
	if errors.Is(err, os.ErrNotExist) {
		archive, pathErr := f.archivePath(id)
		if pathErr != nil {
			unlock()
			return stats, pathErr
		}
		file, compressed, err = openTranscriptScanStream(archive)
		path = archive
	}
	if err != nil {
		unlock()
		return stats, fmt.Errorf("open historical transcript %q: %w", transcript, err)
	}
	var size int64
	if !compressed {
		info, statErr := file.(*os.File).Stat()
		if statErr != nil {
			_ = file.Close()
			unlock()
			return stats, statErr
		}
		size = info.Size()
	}
	stats.lockHold += time.Since(openedAt)
	unlock()
	defer file.Close()
	gzipLine := 0
	decode := func(raw []byte, byteOffset int64, backward bool) (bool, error) {
		lineNumber := gzipLine
		if backward {
			lineNumber = -int(byteOffset) - 1
		}
		line, decodeErr := decodeTranscriptLine(raw, lineNumber, id, transcript)
		if decodeErr != nil {
			return false, decodeErr
		}
		stats.lines++
		return visit(line, stats.direction == "backward"), nil
	}
	if compressed {
		stats.direction = "forward_gzip"
		reader := bufio.NewReaderSize(file, transcriptReadChunk)
		carry := make([]byte, 0, transcriptReadChunk)
		chunk := make([]byte, transcriptReadChunk)
		for {
			if err := ctx.Err(); err != nil {
				stats.stop = "context"
				return stats, err
			}
			unlock = f.lockConv(id, "historical_wake_chunk")
			lockAcquired := time.Now()
			n, readErr := reader.Read(chunk)
			unlock()
			stats.lockHold += time.Since(lockAcquired)
			stats.chunks++
			stats.bytes += int64(n)
			data := append(carry, chunk[:n]...)
			for {
				newline := bytes.IndexByte(data, '\n')
				if newline < 0 {
					carry = append(carry[:0], data...)
					break
				}
				raw := data[:newline+1]
				gzipLine++
				if !notBefore.IsZero() {
					if at, ok := transcriptLineAt(raw); ok && at.Before(notBefore) {
						data = data[newline+1:]
						continue
					}
				}
				stop, decodeErr := decode(raw, 0, false)
				if decodeErr != nil {
					return stats, decodeErr
				}
				if !stop {
					stats.stop = "visitor"
					goto done
				}
				data = data[newline+1:]
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					return stats, readErr
				}
				if len(carry) > 0 {
					return stats, fmt.Errorf("compressed transcript %q has an incomplete final line: %w", transcript, io.ErrUnexpectedEOF)
				}
				stats.stop = "eof"
				break
			}
		}
	} else {
		filer := file.(*os.File)
		cursor := size
		var carry []byte
		// Historical wake reads are strict: absence is meaningful only after a complete file.
		if size > 0 {
			var last [1]byte
			unlock = f.lockConv(id, "historical_wake_chunk")
			lockAcquired := time.Now()
			n, tailErr := filer.ReadAt(last[:], size-1)
			unlock()
			stats.lockHold += time.Since(lockAcquired)
			stats.chunks++
			stats.bytes += int64(n)
			if tailErr != nil {
				return stats, tailErr
			}
			if last[0] != '\n' {
				return stats, fmt.Errorf("conversation transcript %q has an incomplete final line at byte offset %d: %w", transcript, size, io.ErrUnexpectedEOF)
			}
			cursor = size - 1 // the tail probe already consumed the trailing newline
		}
		for cursor > 0 {
			if err := ctx.Err(); err != nil {
				stats.stop = "context"
				return stats, err
			}
			start := cursor - transcriptReadChunk
			if start < 0 {
				start = 0
			}
			buf := make([]byte, cursor-start)
			unlock = f.lockConv(id, "historical_wake_chunk")
			lockAcquired := time.Now()
			_, readErr := filer.ReadAt(buf, start)
			unlock()
			stats.lockHold += time.Since(lockAcquired)
			stats.chunks++
			stats.bytes += int64(len(buf))
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return stats, readErr
			}
			joined := append(buf, carry...)
			for end := len(joined) - 1; end >= 0; {
				i := bytes.LastIndexByte(joined[:end+1], '\n')
				if i < 0 {
					carry = append(carry[:0], joined[:end+1]...)
					break
				}
				raw := joined[i+1 : end+1]
				if len(raw) > 0 {
					stop, decodeErr := decode(raw, start+int64(i+1), true)
					if decodeErr != nil {
						return stats, decodeErr
					}
					if !stop {
						stats.stop = "visitor"
						goto done
					}
				}
				end = i - 1
				carry = carry[:0]
			}
			cursor = start
		}
		if len(carry) > 0 {
			stop, decodeErr := decode(carry, 0, true)
			if decodeErr != nil {
				return stats, decodeErr
			}
			if !stop {
				stats.stop = "visitor"
			} else {
				stats.stop = "start"
			}
		} else if stats.stop == "" {
			stats.stop = "start"
		}
	}
done:
	if stats.stop == "" {
		stats.stop = "eof"
	}
	return stats, nil
}

// transcriptLineAt reads the envelope timestamp without decoding its message
// body, so forward gzip streams can pass older lines without parsing them.
func transcriptLineAt(raw []byte) (time.Time, bool) {
	key := bytes.Index(raw, []byte(`"at":`))
	if key < 0 {
		return time.Time{}, false
	}
	value := raw[key+5:]
	for len(value) > 0 && (value[0] == ' ' || value[0] == '\t') {
		value = value[1:]
	}
	if len(value) == 0 || value[0] != '"' {
		return time.Time{}, false
	}
	end := bytes.IndexByte(value[1:], '"')
	if end < 0 {
		return time.Time{}, false
	}
	var at time.Time
	if json.Unmarshal(value[:end+2], &at) != nil {
		return time.Time{}, false
	}
	return at, true
}
