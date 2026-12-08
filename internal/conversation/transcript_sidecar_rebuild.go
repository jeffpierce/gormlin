package conversation

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

type sidecarPublish func(install func() error) error

type sidecarCountingReader struct {
	reader io.Reader
	bytes  *int64
}

func (r sidecarCountingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	*r.bytes += int64(n)
	return n, err
}

func rebuildTranscriptSidecar(ctx context.Context, file *os.File, source transcriptSidecarSource, id, transcriptID string, folds transcriptSidecarFoldFactory, verify sidecarPublish, report *transcriptIndexReadReport) (pin *transcriptSidecarPin, err error) {
	data, err := os.CreateTemp(filepath.Dir(source.path), filepath.Base(transcriptSidecarPath(source.path))+".*.pages")
	if err != nil {
		return nil, sidecarFailure(transcriptIndexUnavailable, err)
	}
	dataPath := data.Name()
	var installed bool
	defer func() {
		if data != nil {
			err = errors.Join(err, data.Close())
		}
		if !installed {
			retireSidecarFile(dataPath)
			retireSidecarFile(dataPath + ".backing")
		}
	}()

	m := transcriptSidecarManifest{
		Data: filepath.Base(dataPath),
		transcriptIndexCheckpoint: transcriptIndexCheckpoint{SourceSize: source.size, ChangeStamp: source.stamp, Snapshot: transcriptIndexSnapshot{
			SidecarVersion: transcriptSidecarVersion, FoldVersion: transcriptSidecarFoldVersion,
			Binding: transcriptIndexBinding{Revision: 1, Identity: transcriptIndexIdentity{
				ConversationID: id, TranscriptID: transcriptID, FileID: source.fileID, Placement: source.path, Representation: "plain",
			}},
		}},
	}
	section := io.NewSectionReader(file, 0, source.size)
	reader := io.Reader(sidecarCountingReader{reader: section, bytes: &report.TranscriptBytesRead})
	seekable := file
	var zipper *gzip.Reader
	if source.gzip {
		m.Snapshot.Binding.Identity.Representation = "gzip"
		zipper, err = gzip.NewReader(sidecarCountingReader{reader: section, bytes: &report.CompressedBytesRead})
		if err != nil {
			return nil, &sidecarCanonicalRefusal{sidecarFailure(transcriptIndexEvidenceUnreadable, err)}
		}
		backing, err := os.OpenFile(dataPath+".backing", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, errors.Join(err, zipper.Close())
		}
		backingPath := backing.Name()
		defer func() {
			if backing != nil {
				err = errors.Join(err, backing.Close())
			}
		}()
		seekable = backing
		reader = io.TeeReader(sidecarCountingReader{reader: zipper, bytes: &report.ExpandedBytes}, backing)
		defer func() {
			if zipper != nil {
				err = errors.Join(err, zipper.Close())
			}
		}()
		if err = scanSidecarCut(ctx, reader, data, &m, &transcriptSidecarDigest{hash: sha256.New()}, nil, folds, report); err != nil {
			return nil, err
		}
		if err = zipper.Close(); err != nil {
			return nil, err
		}
		zipper = nil
		if report.CompressedBytesRead != source.size {
			return nil, sidecarFailure(transcriptIndexSnapshotChanged, io.ErrUnexpectedEOF)
		}
		if err = setSidecarAnchors(seekable, &m, report); err != nil {
			return nil, err
		}
		if err = errors.Join(backing.Sync(), backing.Close()); err != nil {
			backing = nil
			return nil, err
		}
		backing = nil // Windows finalizes the file stamp on writer close.
		seekable, err = openTranscriptScanFile(backingPath)
		if err != nil {
			return nil, err
		}
		backingInfo, stampErr := observeSidecarFile(source.path, seekable, false)
		if err = errors.Join(stampErr, seekable.Close()); err != nil {
			return nil, err
		}
		m.Snapshot.Binding.Identity.BackingFileID = backingInfo.fileID
		m.BackingStamp = backingInfo.stamp
	} else {
		if err = scanSidecarCut(ctx, reader, data, &m, &transcriptSidecarDigest{hash: sha256.New()}, nil, folds, report); err != nil {
			return nil, err
		}
		if m.Snapshot.CapturedEOF != source.size {
			return nil, sidecarFailure(transcriptIndexSnapshotChanged, io.ErrUnexpectedEOF)
		}
		if err = setSidecarAnchors(seekable, &m, report); err != nil {
			return nil, err
		}
	}

	if err = data.Close(); err != nil {
		data = nil
		return nil, err
	}
	data = nil
	var previous transcriptSidecarManifest
	previousOK := readSidecarRecord(transcriptSidecarPath(source.path), &previous, report) == nil
	pin, err = publishSidecarCut(ctx, file, source, &m, verify, &installed)
	if installed && previousOK && previous.Data != m.Data {
		retireSidecarGeneration(source.path, previous)
	}
	return pin, err
}

func scanSidecarCut(ctx context.Context, reader io.Reader, data *os.File, m *transcriptSidecarManifest, digest *transcriptSidecarDigest, base transcriptIndexPin, folds transcriptSidecarFoldFactory, report *transcriptIndexReadReport) error {
	var apply transcriptIndexApplier
	var finish func() (transcriptSidecarFoldChanges, error)
	if folds != nil {
		var err error
		apply, finish, err = folds(base)
		if err != nil {
			return err
		}
	}
	pages := transcriptSidecarPages{file: data, manifest: m, report: report, dirty: make(map[string]any)}
	if composition, ok := apply.(*transcriptSidecarComposition); ok {
		composition.pages = &pages
		addCommittedReport(report, composition.report)
	}
	s := &m.Snapshot
	b := &s.Binding
	s.Tail = transcriptIndexTail{}
	scan := bufio.NewReaderSize(reader, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, readErr := scan.ReadBytes('\n')
		switch {
		case errors.Is(readErr, io.EOF):
			s.CapturedEOF = b.PrefixBytes + int64(len(raw))
			if len(raw) != 0 {
				s.Tail = transcriptIndexTail{Start: b.PrefixBytes, ObservedEOF: s.CapturedEOF, Cause: transcriptIndexTailIncomplete}
			}
		case readErr != nil:
			if errors.Is(readErr, gzip.ErrChecksum) || errors.Is(readErr, gzip.ErrHeader) || errors.Is(readErr, io.ErrUnexpectedEOF) {
				return &sidecarCanonicalRefusal{sidecarFailure(transcriptIndexEvidenceUnreadable, readErr)}
			}
			return sidecarFailure(transcriptIndexEvidenceUnreadable, readErr)
		default:
			report.TranscriptBytesDecoded += int64(len(raw))
			complete, err := decodeTranscriptIndexLine(b.Identity, b.PrefixBytes, b.LastOrdinal+1, raw)
			if err != nil {
				return &sidecarCanonicalRefusal{err}
			}
			report.LinesDecoded++
			if err = pages.addPosition(complete.Position); err != nil {
				if sidecarCause(err) == transcriptIndexEvidenceUnreadable {
					return &sidecarCanonicalRefusal{err}
				}
				return err
			}
			if apply != nil {
				if err = apply.Apply(ctx, complete); err != nil {
					return err
				}
			}
			digest.add(raw)
			b.PrefixBytes += int64(len(raw))
			b.LastOrdinal++
			b.LastEntryID = complete.Position.EntryID
			report.TotalEntries = b.LastOrdinal
			continue
		}
		break
	}
	if finish != nil {
		sections, err := finish()
		if err != nil {
			return err
		}
		if err := pages.stageFoldChanges(sections); err != nil {
			return err
		}
	}
	if err := digest.checkpoint(m); err != nil {
		return err
	}
	s.DurableBytes = b.PrefixBytes
	return pages.flush()
}

// Sync before scanning. Publication revalidates the captured incarnation and
// exact source stamp, so a changed file cannot inherit this durability proof.
func syncSidecarSource(source transcriptSidecarSource) error {
	path := source.path
	if source.gzip {
		path += gzSuffix
	}
	return syncTranscript(path)
}

func publishSidecarCut(ctx context.Context, file *os.File, source transcriptSidecarSource, m *transcriptSidecarManifest, verify sidecarPublish, installed *bool) (*transcriptSidecarPin, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pin, cause := pinSidecarFiles(file, source, m)
	if pin == nil {
		return nil, sidecarFailure(cause, nil)
	}
	path := transcriptSidecarPath(source.path)
	temp, err := stageSidecarRecord(path, m)
	if err != nil {
		return nil, errors.Join(err, pin.closeMetadataAndBacking(file))
	}
	defer retireSidecarFile(temp)
	if err = verify(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := replaceTranscriptSidecar(temp, path); err != nil {
			return err
		}
		*installed = true
		return nil
	}); err != nil {
		return nil, errors.Join(err, pin.closeMetadataAndBacking(file))
	}
	if err := syncSidecarDirectory(path); err != nil {
		slog.Default().Warn("conversation transcript sidecar publish sync failed", "module", "conversation",
			"conversation_id", m.Snapshot.Binding.Identity.ConversationID, "cause", "directory_sync_failed")
	}
	return pin, nil
}
