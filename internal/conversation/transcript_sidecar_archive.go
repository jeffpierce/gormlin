package conversation

import (
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// Hash the exact bytes that entered gzip. A matching index can then follow
// the representation change without decoding the transcript again.
func gzipWithSidecarProof(sum *[sha256.Size]byte) func(io.Writer, io.Reader) (int64, error) {
	return func(w io.Writer, r io.Reader) (int64, error) {
		if sum == nil {
			return gzipTransform(w, r)
		}
		digest := sha256.New()
		n, err := gzipTransform(w, io.TeeReader(r, digest))
		copy(sum[:], digest.Sum(nil))
		return n, err
	}
}

// archiveProofFor reads only the small manifest before compression. The proof
// is needed only to retarget an already-published, structurally valid index.
func archiveProofFor(path string, sum *[sha256.Size]byte) *[sha256.Size]byte {
	var m transcriptSidecarManifest
	if err := readSidecarRecord(transcriptSidecarPath(path), &m, &transcriptIndexReadReport{}); err != nil ||
		m.validate() != nil || m.Snapshot.Tail.Cause != "" || m.Snapshot.Binding.Identity.Representation != "plain" {
		return nil
	}
	data := sidecarSibling(path, m.Data, "")
	if data == "" {
		return nil
	}
	if _, err := os.Stat(data); err != nil {
		return nil
	}
	sourceFile, source, err := openSidecarSource(path)
	if err != nil {
		return nil
	}
	err = errors.Join(err, sourceFile.Close())
	if err != nil || !source.matches(&m) {
		return nil
	}
	return sum
}

func prepareArchivedSidecar(from, to string, sum [sha256.Size]byte) func(bool) {
	empty := func(bool) {}
	report := transcriptIndexReadReport{}
	var m transcriptSidecarManifest
	manifestPath := transcriptSidecarPath(from)
	if _, err := os.Stat(manifestPath); errors.Is(err, os.ErrNotExist) {
		return empty
	}
	declined := func(reason string) func(bool) {
		slog.Default().Info("conversation transcript sidecar archive retarget declined", "module", "conversation", "path", from, "reason", reason)
		return empty
	}
	if err := readSidecarRecord(manifestPath, &m, &report); err != nil {
		return declined("manifest_unreadable")
	}
	if m.validate() != nil {
		return declined("invalid")
	}
	if m.Snapshot.Tail.Cause != "" {
		return declined("tail_uncertain")
	}
	if m.Snapshot.Binding.Identity.Representation != "plain" {
		return declined("not_plain")
	}
	src, source, err := openSidecarSource(from)
	if err != nil {
		return declined("source_changed")
	}
	if err = src.Close(); err != nil || !source.matches(&m) {
		return declined("source_changed")
	}
	priorData := sidecarSibling(from, m.Data, "")
	if priorData == "" {
		return declined("no_data")
	}
	if _, err := os.Stat(priorData); err != nil {
		return declined("no_data")
	}
	if m.Snapshot.Binding.PrefixSHA256 != sum {
		return declined("digest_mismatch")
	}
	out, err := os.CreateTemp(filepath.Dir(to), filepath.Base(transcriptSidecarPath(to))+".*.pages")
	if err != nil {
		logSidecarRetarget(from, err)
		return empty
	}
	data := out.Name()
	if err := out.Close(); err != nil {
		retireSidecarFile(data)
		logSidecarRetarget(from, err)
		return empty
	}
	retireSidecarFile(data)
	if err := os.Link(priorData, data); err != nil {
		logSidecarRetarget(from, err)
		retireSidecarFile(data)
		return declined("placement_retarget_failed")
	}
	backing := data + ".backing"
	if err := os.Link(from, backing); err != nil {
		retireSidecarFile(data)
		logSidecarRetarget(from, err)
		return declined("placement_retarget_failed")
	}
	return func(removed bool) {
		if removed {
			if err := installArchivedSidecar(to, data, backing, m); err == nil {
				return
			} else {
				logSidecarRetarget(to, err)
				slog.Default().Info("conversation transcript sidecar archive retarget declined", "module", "conversation", "path", from, "reason", "placement_retarget_failed")
			}
		}
		retireSidecarFile(backing)
		retireSidecarFile(data)
	}
}

func installArchivedSidecar(to, data, backing string, m transcriptSidecarManifest) error {
	archived, source, err := openSidecarSource(to)
	if err != nil {
		return err
	}
	if err = archived.Close(); err != nil || !source.gzip {
		return errors.Join(err, errors.New("archive gzip placement unavailable"))
	}
	file, err := openTranscriptScanFile(backing)
	if err != nil {
		return err
	}
	expanded, err := observeSidecarFile(to, file, false)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if expanded.size != m.Snapshot.CapturedEOF {
		return errors.New("archive backing size differs from the proven cut")
	}
	id := &m.Snapshot.Binding.Identity
	id.Placement, id.Representation, id.FileID, id.BackingFileID = to, "gzip", source.fileID, expanded.fileID
	m.Data, m.BackingStamp, m.SourceSize, m.ChangeStamp = filepath.Base(data), expanded.stamp, source.size, source.stamp
	path := transcriptSidecarPath(to)
	var old transcriptSidecarManifest
	oldOK := readSidecarRecord(path, &old, &transcriptIndexReadReport{}) == nil
	temp, err := stageSidecarRecord(path, m)
	if err != nil {
		return err
	}
	defer retireSidecarFile(temp)
	if err = replaceTranscriptSidecar(temp, path); err != nil {
		return err
	}
	if err = syncSidecarDirectory(path); err != nil {
		logSidecarRetarget(to, err)
	}
	if oldOK {
		retireSidecarGeneration(to, old)
	}
	return nil
}

func logSidecarRetarget(path string, err error) {
	cause := "placement_retarget_failed"
	var errno syscall.Errno
	if errors.As(err, &errno) && (errno == 18 || (runtime.GOOS == "windows" && errno == 17)) {
		cause = "cross_volume"
	}
	slog.Default().Warn("conversation transcript sidecar archive retarget deferred", "module", "conversation",
		"path", path, "cause", cause, "error", err.Error())
}
