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
	// Every decline names its reason and, when one exists, the error behind it.
	declined := func(reason string, cause error) func(bool) {
		args := []any{"module", "conversation", "path", from, "reason", reason}
		if cause != nil {
			args = append(args, "error", cause.Error())
		}
		slog.Default().Info("conversation transcript sidecar archive retarget declined", args...)
		return empty
	}
	if err := readSidecarRecord(manifestPath, &m, &report); err != nil {
		return declined("manifest_unreadable", err)
	}
	if err := m.validate(); err != nil {
		return declined("invalid", err)
	}
	if m.Snapshot.Tail.Cause != "" {
		return declined("tail_uncertain", errors.New(string(m.Snapshot.Tail.Cause)))
	}
	if m.Snapshot.Binding.Identity.Representation != "plain" {
		return declined("not_plain", nil)
	}
	src, source, err := openSidecarSource(from)
	if err != nil {
		return declined("source_unreadable", err)
	}
	if err = src.Close(); err != nil {
		return declined("source_unreadable", err)
	}
	if !source.matches(&m) {
		return declined("source_changed", nil)
	}
	priorData := sidecarSibling(from, m.Data, "")
	if priorData == "" {
		return declined("no_data", errors.New("manifest data name is not beside the transcript"))
	}
	if _, err := os.Stat(priorData); err != nil {
		return declined("no_data", err)
	}
	if m.Snapshot.Binding.PrefixSHA256 != sum {
		return declined("digest_mismatch", nil)
	}
	out, err := os.CreateTemp(filepath.Dir(to), filepath.Base(transcriptSidecarPath(to))+".*.pages")
	if err != nil {
		logSidecarRetarget(from, err)
		return declined("placement_retarget_failed", err)
	}
	data := out.Name()
	if err := out.Close(); err != nil {
		retireSidecarFile(data)
		logSidecarRetarget(from, err)
		return declined("placement_retarget_failed", err)
	}
	retireSidecarFile(data)
	if err := os.Link(priorData, data); err != nil {
		logSidecarRetarget(from, err)
		return declined("placement_retarget_failed", err)
	}
	backing := data + ".backing"
	if err := os.Link(from, backing); err != nil {
		retireSidecarFile(data)
		logSidecarRetarget(from, err)
		return declined("placement_retarget_failed", err)
	}
	return func(removed bool) {
		if removed {
			if err := installArchivedSidecar(to, data, backing, m); err == nil {
				return
			} else {
				logSidecarRetarget(to, err)
				declined("placement_retarget_failed", err)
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
	// EXDEV is 18 on Linux and macOS; on Windows 18 is ERROR_NO_MORE_FILES and
	// the cross-volume code is ERROR_NOT_SAME_DEVICE (17).
	crossVolume := syscall.Errno(18)
	if runtime.GOOS == "windows" {
		crossVolume = 17
	}
	if errors.As(err, &errno) && errno == crossVolume {
		cause = "cross_volume"
	}
	slog.Default().Warn("conversation transcript sidecar archive retarget deferred", "module", "conversation",
		"path", path, "cause", cause, "error", err.Error())
}
