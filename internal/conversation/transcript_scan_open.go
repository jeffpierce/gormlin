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
