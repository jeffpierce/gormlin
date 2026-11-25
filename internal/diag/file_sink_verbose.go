package diag

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// While logging is verbose (level below WARN, or a debug module on) the sink
// keeps rolled history for a bounded window instead of the full retention
// policy: segments that ended more than VerboseWindow ago are removed, and the
// newest segments are kept only while their compressed bytes fit
// VerboseCompressedBytes. Both caps apply, so the smaller one wins. The window
// is time-based on purpose: a fixed segment count kept only ~12 minutes of a
// busy INFO log. The variables are package-level so tests can shrink them.
var (
	// VerboseWindow is how long rolled segments are kept while verbose.
	VerboseWindow = 6 * time.Hour
	// VerboseCompressedBytes bounds the compressed rolled segments kept while verbose.
	VerboseCompressedBytes int64 = 256 << 20
)

// SetVerbose tells the sink whether logging is verbose. It takes effect at the
// next rotation or retention pass; nothing is removed here.
func (s *FileSink) SetVerbose(verbose bool) { s.verbose.Store(verbose) }

// pruneVerbose applies the verbose window and byte cap to the segments the
// caller has not already removed. removed and info are updated for the caller's
// budget pass. Each pass that removes anything emits a diag.log.pruned receipt
// with cause verbose_window or verbose_bytes and the cap that fired. A failed
// removal is returned with the cause, never swallowed. The newest rolled\n// segment is always kept by the byte cap so one large segment cannot erase all\n// history.
func (s *FileSink) pruneVerbose(now time.Time, info *RetentionInfo, removed map[string]bool) error {
	if !s.verbose.Load() {
		return nil
	}
	kept := make([]LogSegment, 0, len(info.Segments))
	for _, segment := range info.Segments {
		if !removed[segment.Path] {
			kept = append(kept, segment)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Start.After(kept[j].Start) })
	window, byteCap := VerboseWindow, VerboseCompressedBytes
	var winCount, winBytes, byteCount, byteFreed, newestFit int64
	defer func() {
		if winCount > 0 {
			s.emitPrunedReceipt(winCount, winBytes, "verbose_window", slog.Duration("cap_window", window))
		}
		if byteCount > 0 {
			s.emitPrunedReceipt(byteCount, byteFreed, "verbose_bytes", slog.Int64("cap_compressed_bytes", byteCap))
		}
	}()
	for _, segment := range kept {
		cause := ""
		switch {
		case now.Sub(segment.End) > window:
			cause = "verbose_window"
		case newestFit > 0 && newestFit+segment.CompressedBytes > byteCap:
			cause = "verbose_bytes"
		default:
			newestFit += segment.CompressedBytes
			continue
		}
		if err := os.Remove(segment.Path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove verbose-excess segment %s (%s): %w", filepath.Base(segment.Path), cause, err)
		}
		removed[segment.Path] = true
		if cause == "verbose_window" {
			winCount++
			winBytes += segment.BytesOnDisk
		} else {
			byteCount++
			byteFreed += segment.BytesOnDisk
		}
		info.CompressedBytes -= segment.CompressedBytes
	}
	return nil
}
