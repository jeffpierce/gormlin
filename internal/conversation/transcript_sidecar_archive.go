package conversation

import (
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// Hash the exact bytes that entered gzip. A matching index can then follow
// the representation change without decoding the transcript again.
func gzipWithSidecarProof(sum *[sha256.Size]byte) func(io.Writer, io.Reader) (int64, error) {
	return func(w io.Writer, r io.Reader) (int64, error) {
		digest := sha256.New()
		n, err := gzipTransform(w, io.TeeReader(r, digest))
		copy(sum[:], digest.Sum(nil))
		return n, err
	}
}

func prepareArchivedSidecar(from, to string, sum [sha256.Size]byte) func(bool) {
	empty := func(bool) {}
	report := transcriptIndexReadReport{}
	var m transcriptSidecarManifest
	if err := readSidecarRecord(transcriptSidecarPath(from), &m, &report); err != nil {
		return empty
	}
	if m.validate() != nil || m.Snapshot.Binding.PrefixSHA256 != sum || m.Snapshot.Tail.Cause != "" ||
		m.Snapshot.Binding.Identity.Representation != "plain" {
		return empty
	}
	src, source, err := openSidecarSource(from)
	if err != nil {
		return empty
	}
	if err = src.Close(); err != nil || !source.matches(&m) {
		return empty
	}
	priorData := sidecarSibling(from, m.Data, "")
	if priorData == "" {
		return empty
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
		return empty
	}
	backing := data+".backing"
	if err := os.Link(from, backing); err != nil {
		retireSidecarFile(data)
		logSidecarRetarget(from, err)
		return empty
	}
	return func(removed bool) {
		if removed {
			if err := installArchivedSidecar(to, data, backing, m); err == nil {
				return
			} else {
				logSidecarRetarget(to, err)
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
	slog.Default().Warn("conversation transcript sidecar archive retarget deferred", "module", "conversation",
		"path", path, "cause", "placement_retarget_failed", "error", err.Error())
}
