package conversation

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var transcriptScanOpenFile = openTranscriptScanFile

func openTranscriptScanStream(path string) (io.ReadCloser, bool, error) {
	file, err := transcriptScanOpenFile(path)
	if err == nil {
		return file, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	gz, gzErr := transcriptScanOpenFile(path + gzSuffix)
	if errors.Is(gzErr, os.ErrNotExist) {
		return nil, false, err
	}
	if gzErr != nil {
		return nil, false, gzErr
	}
	reader, readerErr := gzip.NewReader(gz)
	if readerErr != nil {
		return nil, true, errors.Join(fmt.Errorf("open compressed transcript %s: %w", filepath.Base(path+gzSuffix), readerErr), gz.Close())
	}
	return &gzipReadCloser{Reader: reader, file: gz}, true, nil
}

// transcriptRange uses uncompressed byte offsets for both active and archived
// JSONL. Windows readers share delete access so an open view survives a move.
type transcriptRange struct {
	io.ReaderAt
	io.Closer
	size   int64
	source string
}

// Only absence of both source files means an empty history. Opening an
// existing archive can also return ErrNotExist for its expansion directory.
var errTranscriptAbsent = fmt.Errorf("no active or compressed transcript: %w", os.ErrNotExist)

func openTranscriptRange(path string) (*transcriptRange, error) {
	file, err := transcriptScanOpenFile(path)
	if err == nil {
		return plainRange(file)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err = transcriptScanOpenFile(path + gzSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errTranscriptAbsent
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil {
		blocks, size, blockErr := openArchiveBlocks(file, info.Size())
		if blockErr == nil {
			return &transcriptRange{blocks, file, size, "archive_blocks"}, nil
		}
		err = blockErr
	}
	return nil, errors.Join(err, file.Close())
}

func plainRange(file *os.File) (*transcriptRange, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &transcriptRange{file, file, info.Size(), "head_tail"}, nil
}

// Old single-stream archives have no seek points. Only a request for the
// contents of that transcript may expand one. Lists never do this.
func openTranscriptBody(path string) (*transcriptRange, error) {
	file, err := openTranscriptRange(path)
	if !errors.Is(err, errSequentialGzip) {
		return file, err
	}
	expanded, err := expandedTranscript(path + gzSuffix)
	if err != nil {
		return nil, err
	}
	plain, err := transcriptScanOpenFile(expanded)
	if err != nil {
		return nil, err
	}
	file, err = plainRange(plain)
	if err == nil {
		file.source = "legacy_archive_copy"
	}
	return file, err
}
