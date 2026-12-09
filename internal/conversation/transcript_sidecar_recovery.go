package conversation

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
)

const transcriptSidecarAnchorSize = 4096

type transcriptSidecarAppendIntent struct {
	FileID, Stamp              string
	EOF, Size                  int64
	PrefixSHA256, AppendSHA256 [sha256.Size]byte
}

func sidecarIntentPath(path string) string { return transcriptSidecarPath(path) + ".intent" }

// recordSidecarAppendIntent is called only after the canonical suffix is synced.
// The writer still owns the conversation lock, so no append can pass the
// captured size while the durable provenance record is replaced.
func recordSidecarAppendIntent(m *transcriptSidecarManifest, path, fileID string, intentSize int64, appendSHA [sha256.Size]byte) error {
	i := m.Snapshot.Binding.Identity
	if i.Representation != "plain" {
		return sidecarFailure(transcriptIndexUnavailable, fmt.Errorf("append intent requires a plain transcript, got %q", i.Representation))
	}
	if intentSize <= 0 {
		return sidecarFailure(transcriptIndexUnavailable, errors.New("append intent requires a nonempty append"))
	}
	file, source, err := openSidecarSource(path)
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if !source.samePlacement(m) || source.fileID != fileID || source.size != m.SourceSize+intentSize {
		return sidecarFailure(transcriptIndexSnapshotChanged, nil)
	}
	intent := transcriptSidecarAppendIntent{FileID: fileID, Stamp: m.ChangeStamp, EOF: m.SourceSize,
		Size: intentSize, PrefixSHA256: m.Snapshot.Binding.PrefixSHA256, AppendSHA256: appendSHA}
	intentPath := sidecarIntentPath(source.path)
	temp, err := stageSidecarRecord(intentPath, intent)
	if err != nil {
		return err
	}
	defer retireSidecarFile(temp)
	if err := replaceTranscriptSidecar(temp, intentPath); err != nil {
		return err
	}
	return syncSidecarDirectory(intentPath)
}

func sidecarAnchors(file *os.File, m *transcriptSidecarManifest, report *transcriptIndexReadReport) (first, last, tail [sha256.Size]byte, err error) {
	mark := func(start, size int64) ([sha256.Size]byte, error) {
		var raw [transcriptSidecarAnchorSize]byte
		if size != 0 {
			n, err := file.ReadAt(raw[:size], start)
			report.AnchorBytes += int64(n)
			report.TranscriptBytesRead += int64(n)
			if err != nil {
				return [sha256.Size]byte{}, err
			}
		}
		return sha256.Sum256(raw[:size]), nil
	}
	prefix, end := m.Snapshot.Binding.PrefixBytes, m.Snapshot.CapturedEOF
	width := min(prefix, transcriptSidecarAnchorSize)
	if first, err = mark(0, width); err != nil {
		return
	}
	if last = first; prefix > width {
		if last, err = mark(prefix-width, width); err != nil {
			return
		}
	}
	width = min(end-prefix, transcriptSidecarAnchorSize)
	tail, err = mark(end-width, width)
	return
}

func setSidecarAnchors(file *os.File, m *transcriptSidecarManifest, report *transcriptIndexReadReport) error {
	var err error
	m.FirstAnchor, m.LastAnchor, m.TailAnchor, err = sidecarAnchors(file, m, report)
	return err
}

func recoverTranscriptSidecar(ctx context.Context, file *os.File, source transcriptSidecarSource, m transcriptSidecarManifest, folds transcriptSidecarFoldFactory, verify sidecarPublish, report *transcriptIndexReadReport) (*transcriptSidecarPin, error) {
	return recoverTranscriptSidecarWithIntent(ctx, file, source, m, nil, folds, verify, report)
}

func recoverTranscriptSidecarWithIntent(ctx context.Context, file *os.File, source transcriptSidecarSource, m transcriptSidecarManifest,
	memoryIntent *transcriptSidecarAppendIntent, folds transcriptSidecarFoldFactory, verify sidecarPublish, report *transcriptIndexReadReport) (*transcriptSidecarPin, error) {
	if m.validate() != nil || m.SourceSize != m.Snapshot.CapturedEOF || source.size <= m.SourceSize {
		return nil, nil
	}
	var intent transcriptSidecarAppendIntent
	if memoryIntent != nil {
		intent = *memoryIntent
	} else {
		if err := readSidecarRecord(sidecarIntentPath(source.path), &intent, report); err != nil {
			return nil, nil
		}
	}
	if intent.FileID != source.fileID || intent.Stamp != m.ChangeStamp || intent.EOF != m.SourceSize ||
		intent.Size != source.size-m.SourceSize || intent.PrefixSHA256 != m.Snapshot.Binding.PrefixSHA256 {
		return nil, nil
	}
	first, last, tail, err := sidecarAnchors(file, &m, report)
	if err != nil {
		return nil, sidecarFailure(transcriptIndexEvidenceUnreadable, err)
	}
	if first != m.FirstAnchor || last != m.LastAnchor || tail != m.TailAnchor {
		return nil, nil
	}
	base, cause := pinSidecarFiles(file, source, &m)
	if base == nil {
		slog.Default().Debug("conversation transcript sidecar recovery base unavailable", "module", "conversation", "path", source.path, "cause", cause)
		return nil, nil
	}
	defer closeUnpinnedSidecar(base.data)
	data, err := os.OpenFile(base.data.Name(), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	start := m.Snapshot.Binding.PrefixBytes
	// Include the entire previous torn line if a managed append completed it.
	// The append digest covers only bytes after the old observed EOF.
	oldTail := io.NewSectionReader(file, start, intent.EOF-start)
	appended := io.NewSectionReader(file, intent.EOF, intent.Size)
	appendHash := sha256.New()
	input := io.MultiReader(oldTail, io.TeeReader(appended, appendHash))
	reader := sidecarCountingReader{reader: input, bytes: &report.SuffixBytes}
	digest, err := m.resumeHash(file, report)
	if err != nil {
		closeErr := data.Close()
		if closeErr == nil && (sidecarCause(err) == transcriptIndexPrefixChanged || sidecarCause(err) == transcriptIndexChecksumMismatch) {
			return nil, nil
		}
		return nil, errors.Join(err, closeErr)
	}
	m.Snapshot.Binding.Revision++
	m.SourceSize, m.ChangeStamp = source.size, source.stamp
	scanErr := scanSidecarCut(ctx, reader, data, &m, digest, base, folds, report)
	report.TranscriptBytesRead += report.SuffixBytes
	if err = data.Close(); err != nil {
		return nil, errors.Join(scanErr, err)
	}
	if scanErr != nil {
		var invalid *sidecarCanonicalRefusal
		if errors.As(scanErr, &invalid) || sidecarCause(scanErr) == transcriptIndexChecksumMismatch {
			return nil, nil // Recheck deterministically from a clean index.
		}
		return nil, scanErr
	}
	if m.Snapshot.CapturedEOF != source.size || [sha256.Size]byte(appendHash.Sum(nil)) != intent.AppendSHA256 {
		return nil, nil
	}
	if err = setSidecarAnchors(file, &m, report); err != nil {
		return nil, err
	}
	var installed bool
	return publishSidecarCut(ctx, file, source, &m, verify, &installed)
}
