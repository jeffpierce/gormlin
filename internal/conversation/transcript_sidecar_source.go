package conversation

import (
	"errors"
	"os"
)

type transcriptSidecarSource struct {
	path, fileID, stamp string
	size                int64
	gzip                bool
}

func observeSidecarFile(path string, file *os.File, gz bool) (transcriptSidecarSource, error) {
	info, err := file.Stat()
	if err != nil {
		return transcriptSidecarSource{}, err
	}
	if !info.Mode().IsRegular() {
		return transcriptSidecarSource{}, errors.New("transcript backing is not a regular file")
	}
	id, stamp, err := transcriptSidecarFileID(file, info)
	return transcriptSidecarSource{path: path, fileID: id, stamp: stamp, size: info.Size(), gzip: gz}, err
}

func openSidecarSource(path string) (*os.File, transcriptSidecarSource, error) {
	file, err := openTranscriptScanFile(path)
	gz := false
	if errors.Is(err, os.ErrNotExist) {
		gz = true
		file, err = openTranscriptScanFile(path + gzSuffix)
	}
	if err != nil {
		return nil, transcriptSidecarSource{}, err
	}
	source, err := observeSidecarFile(path, file, gz)
	if err != nil {
		return nil, source, errors.Join(err, file.Close())
	}
	return file, source, nil
}

func (s transcriptSidecarSource) matches(m *transcriptSidecarManifest) bool {
	return s.samePlacement(m) && s.size == m.SourceSize && s.stamp == m.ChangeStamp
}

func (s transcriptSidecarSource) samePlacement(m *transcriptSidecarManifest) bool {
	id := m.Snapshot.Binding.Identity
	return id.Placement == s.path && id.FileID == s.fileID &&
		(id.Representation == "gzip") == s.gzip
}
