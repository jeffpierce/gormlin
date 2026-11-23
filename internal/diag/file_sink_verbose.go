package diag

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// VerboseSegmentCap is how many rolled log segments are kept while logging is
// verbose (level below WARN, or a debug module on). Verbose output is large and
// short-lived, so the older history is pruned on the next rotation instead of
// being left to fill the byte budget.
const VerboseSegmentCap = 2

// SetVerbose tells the sink whether logging is verbose. It takes effect at the
// next rotation or retention pass; nothing is removed here.
func (s *FileSink) SetVerbose(verbose bool) { s.verbose.Store(verbose) }

// pruneVerbose removes every rolled segment beyond the newest VerboseSegmentCap
// while the sink is verbose. removed and info are updated for the caller's
// budget pass. A failed removal is returned with the cause, never swallowed.
func (s *FileSink) pruneVerbose(info *RetentionInfo, removed map[string]bool) error {
	if !s.verbose.Load() {
		return nil
	}
	kept := make([]LogSegment, 0, len(info.Segments))
	for _, segment := range info.Segments {
		if !removed[segment.Path] {
			kept = append(kept, segment)
		}
	}
	if len(kept) <= VerboseSegmentCap {
		return nil
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Start.After(kept[j].Start) })
	var count, bytes int64
	defer func() {
		if count > 0 {
			s.emitPrunedReceipt(count, bytes, "verbose_cap")
		}
	}()
	for _, segment := range kept[VerboseSegmentCap:] {
		if err := os.Remove(segment.Path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove verbose-excess segment %s: %w", filepath.Base(segment.Path), err)
		}
		removed[segment.Path] = true
		count++
		bytes += segment.BytesOnDisk
		info.CompressedBytes -= segment.CompressedBytes
	}
	return nil
}
