package diag

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var retentionOperationCounter atomic.Uint64

func (s *FileSink) nextSegmentEnd(start time.Time) int64 {
	now := time.Now().UnixNano()
	if now <= start.UnixNano() {
		now = start.UnixNano() + 1
	}
	if now <= s.lastEndNano {
		now = s.lastEndNano + 1
	}
	s.lastEndNano = now
	return now
}

func (s *FileSink) segmentPath(startNano, endNano int64) string {
	return fmt.Sprintf("%s.segment-%d-%d.gz", s.path, startNano, endNano)
}

func (s *FileSink) compressSegment(source string, startNano, endNano int64) (string, int64, int64, error) {
	destination := s.segmentPath(startNano, endNano)
	temporary := destination + ".tmp-" + retentionOperationID()
	in, err := os.Open(source)
	if err != nil {
		return "", 0, 0, err
	}
	out, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileSinkMode)
	if err != nil {
		_ = in.Close()
		return "", 0, 0, err
	}
	// BestSpeed: this runs on the log writer between rotations; a short pause
	// matters more than a few percent of ratio.
	gz, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	uncompressed, copyErr := io.Copy(gz, in)
	closeInErr := in.Close()
	closeGZErr := gz.Close()
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := firstError(copyErr, closeInErr, closeGZErr, syncErr, closeErr); err != nil {
		_ = os.Remove(temporary)
		return "", 0, uncompressed, err
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return "", 0, uncompressed, err
	}
	stat, err := os.Stat(destination)
	if err != nil {
		_ = os.Remove(destination)
		return "", 0, uncompressed, err
	}
	if err := os.Remove(source); err != nil {
		_ = os.Remove(destination)
		return "", 0, uncompressed, err
	}
	return destination, stat.Size(), uncompressed, nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *FileSink) migrateLegacySegments() error {
	info, err := InspectRetention(s.path, s.budgetBytes, s.maxAge)
	if err != nil {
		return err
	}
	legacy := make([]LogSegment, 0)
	for _, segment := range info.Segments {
		if !segment.Compressed {
			legacy = append(legacy, segment)
		}
	}
	sort.Slice(legacy, func(i, j int) bool {
		if !legacy[i].Start.Equal(legacy[j].Start) {
			return legacy[i].Start.Before(legacy[j].Start)
		}
		return legacySegmentIndex(s.path, legacy[i].Path) > legacySegmentIndex(s.path, legacy[j].Path)
	})
	for _, segment := range legacy {
		start := segment.Start.UnixNano()
		end := start + 1
		for fileExists(s.segmentPath(start, end)) {
			start++
			end++
		}
		path, compressed, uncompressed, err := s.compressSegment(segment.Path, start, end)
		if err != nil {
			return fmt.Errorf("compress %s: %w", filepath.Base(segment.Path), err)
		}
		if end > s.lastEndNano {
			s.lastEndNano = end
		}
		s.emitRotatedReceipt(path, compressed, uncompressed, "legacy_migration")
	}
	return nil
}

func legacySegmentIndex(activePath, segmentPath string) int {
	name := filepath.Base(segmentPath)
	suffix := strings.TrimPrefix(name, filepath.Base(activePath)+".")
	index, err := strconv.Atoi(suffix)
	if err != nil || index < 1 {
		return 0
	}
	return index
}

func (s *FileSink) setLastSegmentEnd() {
	info, err := InspectRetention(s.path, s.budgetBytes, s.maxAge)
	if err != nil {
		return
	}
	for _, segment := range info.Segments {
		if end := segment.End.UnixNano(); end > s.lastEndNano {
			s.lastEndNano = end
		}
	}
}

// anchorActiveStart sets when the active file began. A file opened with content
// in it began when the newest segment ended (rotate starts each active file
// there); its modification time is only when the previous session last wrote,
// which made a boot-time segment of an 8 MiB file look like five seconds of
// output. An empty or unanchored file starts at its modification time.
func (s *FileSink) anchorActiveStart(modTime time.Time) {
	s.activeStart = modTime
	if s.bytes == 0 || s.lastEndNano == 0 {
		return
	}
	if began := time.Unix(0, s.lastEndNano).UTC(); began.Before(modTime) {
		s.activeStart = began
	}
}

func (s *FileSink) pruneSegments(now time.Time) error {
	info, err := InspectRetention(s.path, s.currentBudget(), s.currentMaxAge())
	if err != nil {
		return err
	}
	removed := map[string]bool{}
	// The next age-out is read from what this pass left, so maintenance is
	// armed for it (file_sink_maintenance.go).
	defer func() { s.nextAgeOut = earliestAgeOut(info.Segments, removed, info.MaxAge) }()
	var ageCount, ageBytes int64
	for _, segment := range info.Segments {
		if now.Sub(segment.End) <= info.MaxAge {
			continue
		}
		if err := os.Remove(segment.Path); err != nil && !os.IsNotExist(err) {
			if ageCount > 0 {
				s.emitPrunedReceipt(ageCount, ageBytes, "age")
			}
			return fmt.Errorf("remove aged segment %s: %w", filepath.Base(segment.Path), err)
		}
		removed[segment.Path] = true
		ageCount++
		ageBytes += segment.BytesOnDisk
		info.CompressedBytes -= segment.CompressedBytes
	}
	if ageCount > 0 {
		s.emitPrunedReceipt(ageCount, ageBytes, "age")
	}
	if err := s.pruneVerbose(now, &info, removed); err != nil {
		return err
	}
	if info.CompressedBytes <= info.BudgetBytes {
		return nil
	}
	oldest := append([]LogSegment(nil), info.Segments...)
	sort.Slice(oldest, func(i, j int) bool { return oldest[i].Start.Before(oldest[j].Start) })
	var count, bytes int64
	for _, segment := range oldest {
		if info.CompressedBytes <= info.BudgetBytes {
			break
		}
		if removed[segment.Path] {
			continue
		}
		if now.Sub(segment.End) > info.MaxAge {
			continue
		}
		if err := os.Remove(segment.Path); err != nil && !os.IsNotExist(err) {
			if count > 0 {
				s.emitPrunedReceipt(count, bytes, "budget")
			}
			return fmt.Errorf("remove over-budget segment %s: %w", filepath.Base(segment.Path), err)
		}
		removed[segment.Path] = true
		count++
		bytes += segment.BytesOnDisk
		info.CompressedBytes -= segment.CompressedBytes
	}
	if count > 0 {
		s.emitPrunedReceipt(count, bytes, "budget")
	}
	return nil
}

func (s *FileSink) emitRotatedReceipt(segment string, compressed, uncompressed int64, cause string) {
	s.writeRetentionReceipt("diag.log.rotated", "compress", cause,
		slog.String("segment", filepath.Base(segment)),
		slog.Int64("bytes", uncompressed),
		slog.Int64("uncompressed_bytes", uncompressed),
		slog.Int64("compressed_bytes", compressed),
	)
}

func (s *FileSink) emitPrunedReceipt(count, bytes int64, cause string, caps ...slog.Attr) {
	s.writeRetentionReceipt("diag.log.pruned", "remove", cause, append([]slog.Attr{
		slog.Int64("segments_removed", count),
		slog.Int64("bytes_freed", bytes),
	}, caps...)...)
}

func (s *FileSink) writeRetentionReceipt(message, decision, cause string, attrs ...slog.Attr) {
	record := slog.NewRecord(time.Now(), slog.LevelInfo, message, 0)
	record.AddAttrs(
		slog.String("module", "diag"),
		slog.String("operation_id", retentionOperationID()),
		slog.String("decision", decision),
		slog.String("cause", cause),
	)
	record.AddAttrs(attrs...)
	if err := s.currentHandler().Handle(context.Background(), record); err != nil {
		s.noteWriteError(fmt.Errorf("diag: write retention receipt %s: %w", message, err))
	} else {
		s.reportWriteRecovery()
	}
}

func retentionOperationID() string {
	return fmt.Sprintf("diag-%d-%d", time.Now().UnixNano(), retentionOperationCounter.Add(1))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
