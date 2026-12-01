package conversation

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// checkTranscriptTail provides the strict replay check without rebuilding the
// transcript state. Plain JSONL needs one seek and one byte; gzip must stream
// to EOF to verify its trailer and find the decompressed final byte.
func checkTranscriptTail(path, transcript string, completeLines int) (int64, error) {
	file, compressed, err := openTranscriptStream(path)
	if err != nil {
		return 0, fmt.Errorf("open conversation transcript %q: %w", transcript, err)
	}
	defer file.Close()
	var fileSize, bytesRead int64
	var last byte
	if !compressed {
		f := file.(*os.File)
		info, statErr := f.Stat()
		if statErr != nil {
			return 0, statErr
		}
		fileSize = info.Size()
		if fileSize > 0 {
			if _, err = f.Seek(-1, io.SeekEnd); err != nil {
				return 0, err
			}
			var b [1]byte
			if _, err = io.ReadFull(f, b[:]); err != nil {
				return 0, err
			}
			bytesRead = 1
			last = b[0]
		}
	} else {
		w := &tailCounter{}
		if _, err = io.Copy(w, file); err != nil {
			return w.n, fmt.Errorf("read compressed conversation transcript %q: %w", transcript, err)
		}
		fileSize, bytesRead, last = w.n, w.n, w.last
	}
	if fileSize > 0 && last != '\n' {
		return bytesRead, fmt.Errorf("conversation transcript %q has an incomplete final line %d; read-only dump did not repair it: %w",
			transcript, completeLines+1, errors.Join(io.ErrUnexpectedEOF, io.EOF))
	}
	return bytesRead, nil
}

type tailCounter struct {
	n    int64
	last byte
}

func (w *tailCounter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.n += int64(len(p))
		w.last = p[len(p)-1]
	}
	return len(p), nil
}
