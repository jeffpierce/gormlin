package jobprocess

import (
	"errors"
	"os"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readerClosures keeps the result of each owned reader close. Both the read
// goroutine and process cleanup may request it; neither can erase a failure.
type readerClosures struct {
	once [2]sync.Once
	err  [2]error
}

func (r *readerClosures) close(index int, file *os.File) error {
	r.once[index].Do(func() {
		if file != nil {
			r.err[index] = failure("pipe_reader_close_unconfirmed", seam.ErrJobProcessReaderCloseUnconfirmed)
			if err := file.Close(); err != nil {
				r.err[index] = failure("pipe_reader_close", errors.Join(seam.ErrJobProcessReaderCloseUnconfirmed, err))
			} else {
				r.err[index] = nil
			}
		}
	})
	return r.err[index]
}

func (p *processPipes) closeReaders() error {
	return errors.Join(p.readers.close(0, p.out), p.readers.close(1, p.stderr))
}
