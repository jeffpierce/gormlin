package jobprocess

import (
	"errors"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type pipeResult struct {
	source seam.JobOutputSource
	bytes  int64
	err    error
}

func readPipe(file *os.File, closeReader func() error, source seam.JobOutputSource, sink seam.JobOutputSink, done chan<- pipeResult) {
	result := pipeResult{source: source}
	defer func() { result.err = errors.Join(result.err, closeReader()); done <- result }()
	buf := make([]byte, seam.JobOutputChunkBytes)
	for {
		n, err := file.Read(buf)
		if n > 0 {
			result.bytes += int64(n)
			if sink != nil && result.err == nil && deliver(sink, source, buf[:n]) {
				result.err = failure("output_sink", errors.New("output sink panicked"))
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				result.err = errors.Join(result.err, failure("pipe_read", err))
			}
			return
		}
	}
}

func deliver(sink seam.JobOutputSink, source seam.JobOutputSource, data []byte) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	sink(source, data)
	return false
}
