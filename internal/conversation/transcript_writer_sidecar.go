package conversation

import (
	"crypto/sha256"
	"encoding"
	"errors"
	"hash"
	"io"
	"os"
	"time"

	"log/slog"
)

type transcriptWriterSidecarState struct {
	manifest   transcriptSidecarManifest
	fileID     string
	size       int64 // cumulative bytes after manifest.SourceSize
	durable    int64
	generation uint64
	appendHash hash.Hash
	active     bool
	present    bool
	dirty      bool
	timer      *time.Timer
	pending    bool
	cause      string
}

var transcriptSidecarIntentQuietWindow = 250 * time.Millisecond

func (f *TranscriptFiles) writerSidecar(id, path string) *transcriptWriterSidecarState {
	if value, ok := f.writerSidecars.Load(id); ok {
		return value.(*transcriptWriterSidecarState)
	}
	s := &transcriptWriterSidecarState{}
	manifestPath := transcriptSidecarPath(path)
	if _, err := os.Stat(manifestPath); errors.Is(err, os.ErrNotExist) {
		actual, _ := f.writerSidecars.LoadOrStore(id, s)
		return actual.(*transcriptWriterSidecarState)
	} else if err != nil {
		s.present, s.cause = true, err.Error()
		actual, _ := f.writerSidecars.LoadOrStore(id, s)
		return actual.(*transcriptWriterSidecarState)
	}
	s.present = true
	var report transcriptIndexReadReport
	var m transcriptSidecarManifest
	if err := readSidecarRecord(manifestPath, &m, &report); err != nil || m.validate() != nil {
		if err != nil {
			s.cause = err.Error()
		} else {
			s.cause = "invalid_sidecar_manifest"
		}
		actual, _ := f.writerSidecars.LoadOrStore(id, s)
		return actual.(*transcriptWriterSidecarState)
	}
	file, source, err := openSidecarSource(path)
	if err == nil {
		defer file.Close()
		if source.gzip || !source.samePlacement(&m) || source.size < m.SourceSize {
			err = errors.New("sidecar source is not a matching append-only transcript")
		} else {
			suffix := source.size - m.SourceSize
			var intent transcriptSidecarAppendIntent
			if suffix > 0 {
				err = readSidecarRecord(sidecarIntentPath(path), &intent, &report)
				if err == nil && (intent.FileID != source.fileID || intent.Stamp != m.ChangeStamp || intent.EOF != m.SourceSize || intent.Size != suffix || intent.PrefixSHA256 != m.Snapshot.Binding.PrefixSHA256) {
					err = errors.New("sidecar append intent does not cover the current suffix")
				}
			}
			if err == nil {
				d := sha256.New()
				if suffix > 0 {
					_, err = io.CopyN(d, io.NewSectionReader(file, m.SourceSize, suffix), suffix)
					if err == nil && [sha256.Size]byte(d.Sum(nil)) != intent.AppendSHA256 {
						err = errors.New("sidecar suffix differs from its append intent")
					}
				}
				if err == nil {
					s.manifest, s.fileID, s.size, s.durable, s.active = m, source.fileID, suffix, suffix, true
					s.appendHash = d
				}
			}
		}
	}
	if err != nil {
		s.cause = err.Error()
	}
	actual, _ := f.writerSidecars.LoadOrStore(id, s)
	return actual.(*transcriptWriterSidecarState)
}

func writerSidecarDigest(state hash.Hash) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	encoded, err := state.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return digest, err
	}
	copyState := sha256.New()
	if err = copyState.(encoding.BinaryUnmarshaler).UnmarshalBinary(encoded); err != nil {
		return digest, err
	}
	copy(digest[:], copyState.Sum(nil))
	return digest, nil
}

func (f *TranscriptFiles) resetWriterSidecar(id string, m transcriptSidecarManifest) {
	if value, ok := f.writerSidecars.Load(id); ok {
		if timer := value.(*transcriptWriterSidecarState).timer; timer != nil {
			timer.Stop()
		}
	}
	f.writerSidecars.Store(id, &transcriptWriterSidecarState{manifest: m, fileID: m.Snapshot.Binding.Identity.FileID, appendHash: sha256.New(), active: true, present: true})
	_ = os.Remove(sidecarIntentPath(m.Snapshot.Binding.Identity.Placement))
}

func (f *TranscriptFiles) publishWriterSidecarCut(id, path string, publish func() error) error {
	if err := publish(); err != nil {
		return err
	}
	var report transcriptIndexReadReport
	var manifest transcriptSidecarManifest
	if err := readSidecarRecord(transcriptSidecarPath(path), &manifest, &report); err != nil {
		return err
	}
	f.resetWriterSidecar(id, manifest)
	return nil
}

// snapshotWriterAppendIntentLocked reads only in-memory writer state. The
// caller holds the conversation lock and has already captured source and
// manifest outside that lock.
func (f *TranscriptFiles) snapshotWriterAppendIntentLocked(id string, source transcriptSidecarSource,
	manifest *transcriptSidecarManifest, manifestErr error) (*transcriptSidecarAppendIntent, error) {
	var intent *transcriptSidecarAppendIntent
	if manifestErr == nil && manifest.validate() == nil {
		if value, ok := f.writerSidecars.Load(id); ok {
			s := value.(*transcriptWriterSidecarState)
			if s.active && s.dirty {
				base := s.manifest
				if source.gzip || !source.samePlacement(manifest) || !source.samePlacement(&base) ||
					s.fileID != source.fileID || manifest.SourceSize != base.SourceSize || manifest.ChangeStamp != base.ChangeStamp ||
					manifest.Snapshot.Binding.PrefixSHA256 != base.Snapshot.Binding.PrefixSHA256 ||
					source.size != manifest.SourceSize+s.size {
					return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
				}
				digest, err := writerSidecarDigest(s.appendHash)
				if err != nil {
					return nil, sidecarFailure(transcriptIndexSnapshotChanged, err)
				}
				intent = &transcriptSidecarAppendIntent{FileID: s.fileID, Stamp: base.ChangeStamp, EOF: base.SourceSize,
					Size: s.size, PrefixSHA256: base.Snapshot.Binding.PrefixSHA256, AppendSHA256: digest}
			}
		}
	}
	return intent, nil
}

func (f *TranscriptFiles) snapshotWriterAppendIntent(id string, source transcriptSidecarSource,
	manifest *transcriptSidecarManifest, manifestErr error, report *transcriptIndexReadReport) (*transcriptSidecarAppendIntent, error) {
	started := time.Now()
	unlock := f.sidecarStateLock(id, "sidecar_intent_snapshot", report)
	intent, err := f.snapshotWriterAppendIntentLocked(id, source, manifest, manifestErr)
	unlock()
	if err == nil && intent != nil {
		slog.Default().Debug("conversation transcript sidecar append intent", "module", "conversation", "conversation_id", id,
			"cut_eof", intent.EOF, "intent_size", intent.Size, "trigger", "acquire", "elapsed_us", time.Since(started).Microseconds())
	}
	return intent, err
}

func (f *TranscriptFiles) prepareWriterAppend(id, path string, body []byte) bool {
	s := f.writerSidecar(id, path)
	if !s.active || len(body) == 0 {
		if s.present && !s.active {
			cause := s.cause
			if cause == "" {
				cause = "sidecar_append_provenance_unavailable"
			}
			slog.Default().Warn("conversation transcript sidecar append intent failed", "module", "conversation", "conversation_id", id, "cause", cause)
		}
		return false
	}
	s.pending = true
	return true
}

func (f *TranscriptFiles) finishWriterAppend(id, path string, body []byte, durable bool) {
	if value, ok := f.writerSidecars.Load(id); ok {
		s := value.(*transcriptWriterSidecarState)
		if s.active && s.pending {
			n, err := s.appendHash.Write(body)
			s.pending = false
			if err != nil || n != len(body) {
				if err == nil {
					err = io.ErrShortWrite
				}
				s.active, s.present, s.cause = false, true, err.Error()
				slog.Default().Warn("conversation transcript sidecar append intent failed", "module", "conversation", "conversation_id", id, "cause", err.Error())
				return
			}
			s.size += int64(len(body))
			s.dirty = true
			s.generation++
			if durable {
				s.durable = s.size
			}
			f.scheduleWriterIntentFlush(id, path, s, transcriptSidecarIntentQuietWindow)
		}
	}
}

func (f *TranscriptFiles) abortWriterAppend(id string) {
	if value, ok := f.writerSidecars.Load(id); ok {
		s := value.(*transcriptWriterSidecarState)
		s.pending = false
	}
}
