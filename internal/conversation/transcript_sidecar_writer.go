package conversation

import (
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"log/slog"
	"os"
	"time"
)

func (w *transcriptIndexWriter) publishLive(m *transcriptSidecarManifest) error {
	id := m.Snapshot.Binding.Identity
	file, source, err := openSidecarSource(id.Placement)
	if err != nil {
		return err
	}
	if !source.samePlacement(m) || source.size != m.Snapshot.CapturedEOF {
		return errors.Join(sidecarFailure(transcriptIndexSnapshotChanged, nil), file.Close())
	}
	m.SourceSize, m.ChangeStamp = source.size, source.stamp
	if err := setSidecarAnchors(file, m, &w.receipt.transcriptIndexReadReport); err != nil {
		return errors.Join(err, file.Close())
	}
	pin, cause := pinSidecarFiles(file, source, m)
	if pin == nil {
		return errors.Join(sidecarFailure(cause, nil), file.Close())
	}
	old := w.pin
	w.pin = pin
	w.entry.indexLive = &pin.manifest
	if err := old.Close(); err != nil {
		w.logWrite("close_failed", transcriptIndexEvidenceUnreadable, err, m.Snapshot)
	}
	return nil
}

func saveWriterSidecar(m *transcriptSidecarManifest) error {
	if err := m.validate(); err != nil {
		return err
	}
	path := transcriptSidecarPath(m.Snapshot.Binding.Identity.Placement)
	temp, err := stageSidecarRecord(path, m)
	if err != nil {
		return err
	}
	defer retireSidecarFile(temp)
	if err := replaceTranscriptSidecar(temp, path); err != nil {
		return err
	}
	return syncSidecarDirectory(path)
}

// The intent covers the full suffix after the last installed manifest. When
// Sync is pending, extend it using only the already managed unsaved suffix.
func (w *transcriptIndexWriter) prepareAppendIntent() (func([]byte) error, error) {
	current := &w.pin.manifest
	path := current.Snapshot.Binding.Identity.Placement
	var durable transcriptSidecarManifest
	if err := readSidecarRecord(transcriptSidecarPath(path), &durable, &w.receipt.transcriptIndexReadReport); err != nil {
		return nil, err
	}
	if err := durable.validate(); err != nil {
		return nil, err
	}
	if durable.Data != current.Data || durable.Snapshot.Binding.Identity.FileID != current.Snapshot.Binding.Identity.FileID ||
		durable.SourceSize > current.SourceSize {
		return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
	}
	suffix := current.SourceSize - durable.SourceSize
	digest := sha256.New()
	base := transcriptSidecarAppendIntent{FileID: durable.Snapshot.Binding.Identity.FileID, Stamp: durable.ChangeStamp,
		EOF: durable.SourceSize, PrefixSHA256: durable.Snapshot.Binding.PrefixSHA256, Size: suffix}
	install := func(body []byte) error {
		candidate := base
		copyHash, err := digest.(hash.Cloner).Clone()
		if err != nil {
			return err
		}
		_, _ = copyHash.Write(body)
		candidate.Size += int64(len(body))
		copy(candidate.AppendSHA256[:], copyHash.Sum(nil))
		return installSidecarAppendIntent(path, candidate)
	}
	if suffix == 0 {
		if durable.ChangeStamp != current.ChangeStamp {
			return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
		}
		return install, nil
	}
	// Prove all prior bytes against the intent before extending it.
	var previous transcriptSidecarAppendIntent
	if err := readSidecarRecord(sidecarIntentPath(path), &previous, &w.receipt.transcriptIndexReadReport); err != nil {
		return nil, err
	}
	if previous.FileID != durable.Snapshot.Binding.Identity.FileID || previous.Stamp != durable.ChangeStamp ||
		previous.EOF != durable.SourceSize || previous.Size != suffix ||
		previous.PrefixSHA256 != durable.Snapshot.Binding.PrefixSHA256 {
		return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
	}
	n, err := io.Copy(digest, io.NewSectionReader(w.pin.file, durable.SourceSize, suffix))
	w.receipt.TranscriptBytesRead += n
	w.receipt.SuffixBytes += n
	if err != nil || n != suffix {
		return nil, sidecarFailure(transcriptIndexEvidenceUnreadable, errors.Join(err, io.ErrUnexpectedEOF))
	}
	if [sha256.Size]byte(digest.Sum(nil)) != previous.AppendSHA256 {
		return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
	}
	return install, nil
}

func (f *TranscriptFiles) retryTranscriptSync(id, path string) {
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	if f.syncing == nil {
		f.syncing = make(map[string]bool)
	}
	if !f.syncing[id] {
		f.syncing[id] = true
		go f.runTranscriptSyncRetry(id, path)
	}
}

func (f *TranscriptFiles) runTranscriptSyncRetry(id, path string) {
	entry := f.convEntry(id)
	report := transcriptIndexReadReport{}
	readID := newUUID()
	for attempt, wait := range transcriptSyncBackoff {
		time.Sleep(wait)
		unlock := f.sidecarStateLock(id, "append_sync_retry", &report)
		live := entry.indexLive
		var file *os.File
		var err error
		if live != nil && live.Snapshot.Binding.Identity.Placement == path {
			file, err = openTranscriptSyncFile(path)
		}
		unlock()

		if file != nil {
			// Sync the captured file only. A newer cut requires its own Sync.
			source, statErr := observeSidecarFile(path, file, false)
			switch {
			case statErr != nil:
				err = errors.Join(statErr, file.Close())
			case !source.matches(live):
				err = errors.Join(sidecarFailure(transcriptIndexSnapshotChanged, nil), file.Close())
			default:
				err = errors.Join(transcriptFileSync(file), file.Close())
			}
		}
		unlock = f.sidecarStateLock(id, "append_sync_retry", &report)
		disposition := "retry"
		cause := transcriptIndexCause("transcript_sync_failed")
		if entry.indexLive == live {
			switch {
			case live == nil || file == nil && errors.Is(err, os.ErrNotExist):
				disposition, cause = "stopped", transcriptIndexMissing
			case err == nil:
				now, current, currentErr := openSidecarSource(path)
				if currentErr == nil {
					currentErr = now.Close()
				}
				if currentErr != nil || !current.matches(live) {
					disposition, cause = "stopped", transcriptIndexSnapshotChanged
				} else {
					candidate := *live
					candidate.Snapshot.DurableBytes = candidate.Snapshot.Binding.PrefixBytes
					err = saveWriterSidecar(&candidate)
					entry.indexLive = &candidate
					if err == nil {
						disposition, cause = "published", ""
					} else {
						cause = "sidecar_save_failed"
					}
				}
			}
		} else {
			cause = transcriptIndexSnapshotChanged
		}
		last := attempt == len(transcriptSyncBackoff)-1
		if last && disposition == "retry" {
			disposition = "exhausted"
		}
		done := disposition != "retry"
		if done {
			f.mapMu.Lock()
			delete(f.syncing, id)
			f.mapMu.Unlock()
		}
		unlock()
		r := transcriptIndexReceipt{ReadID: readID, Caller: "append_sync_retry", Site: "append_sync_retry",
			Reason: "durability", ConversationID: id, Outcome: disposition, Cause: cause,
			SidecarVersion: transcriptSidecarVersion, transcriptIndexReadReport: report}
		if live != nil {
			r.TranscriptID = live.Snapshot.Binding.Identity.TranscriptID
			r.PrefixBytes, r.CapturedEOF = live.Snapshot.Binding.PrefixBytes, live.Snapshot.CapturedEOF
		}
		args := append(r.logArgs(), "attempt", attempt+1)
		if disposition == "exhausted" {
			slog.Warn("conversation transcript sync retry", args...)
		} else {
			slog.Info("conversation transcript sync retry", args...)
		}
		if done {
			return
		}
	}
}
