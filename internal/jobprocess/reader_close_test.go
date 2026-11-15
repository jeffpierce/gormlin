package jobprocess

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReaderCloseFailureIsRetainedForAllOwners(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	var closes readerClosures
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := closes.close(0, reader); !errors.Is(err, os.ErrClosed) {
				t.Errorf("close result lost: %v", err)
			}
		}()
	}
	group.Wait()
	if err := closes.close(0, reader); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("late close result lost: %v", err)
	}
	if err := closes.close(0, reader); !seam.JobCleanupUnobservable(err) {
		t.Fatalf("cached close failure did not retain its unobservable classification: %v", err)
	}
}
