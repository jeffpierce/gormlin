package joboutput

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOfferCoalescesTinyWritesBeforeByteBound(t *testing.T) {
	capture := &capture{wake: make(chan struct{}, 1), lossReasons: map[string]bool{}}
	want := strings.Repeat("palacesemantic: family.go, request.go\r\n", 23)
	for i := 0; i < len(want); {
		end := min(i+1, len(want))
		capture.Offer(seam.JobStdout, []byte(want[i:end]))
		i = end
	}
	if len(capture.queue) != 1 || string(capture.queue[0].data) != want {
		t.Fatalf("tiny writes were not coalesced losslessly: chunks=%d bytes=%d", len(capture.queue), capture.queueBytes)
	}
	if capture.droppedBytes != 0 || capture.observedThrough != int64(len(want)) {
		t.Fatalf("coverage says dropped=%d observed=%d, want 0 and %d", capture.droppedBytes, capture.observedThrough, len(want))
	}
}

// A full queue is back-pressure. Only a worker that takes nothing for the
// stall bound turns waiting into loss, and then each later Offer drops at
// once (no second wait) until the worker takes a chunk again.
func TestOfferDropsOnlyWhenPublisherStallsAndRecordsWhy(t *testing.T) {
	capture := &capture{wake: make(chan struct{}, 1), lossReasons: map[string]bool{}, stallBound: 50 * time.Millisecond}
	began := time.Now()
	capture.Offer(seam.JobStdout, make([]byte, seam.JobOutputQueueBytes+1))
	if waited := time.Since(began); waited < 50*time.Millisecond {
		t.Fatalf("Offer dropped after %s, before the stall bound", waited)
	}
	if capture.queueBytes != seam.JobOutputQueueBytes || capture.droppedBytes != 1 || !capture.lossReasons[lossStalled] || !capture.stalled {
		t.Fatalf("stall receipt mismatch: queued=%d dropped=%d reasons=%v stalled=%v", capture.queueBytes, capture.droppedBytes, capture.lossReasons, capture.stalled)
	}
	began = time.Now()
	capture.Offer(seam.JobStderr, []byte("x"))
	if waited := time.Since(began); waited > 25*time.Millisecond || capture.droppedBytes != 2 {
		t.Fatalf("a declared stall waited %s again or kept the byte (dropped=%d)", waited, capture.droppedBytes)
	}
	capture.mu.Lock()
	taken := capture.queue[0]
	capture.queue = capture.queue[1:]
	capture.queueBytes -= len(taken.data)
	capture.tookChunkLocked()
	capture.mu.Unlock()
	capture.Offer(seam.JobStdout, []byte("y"))
	if capture.stalled || capture.droppedBytes != 2 || capture.observedThrough != int64(seam.JobOutputQueueBytes)+3 {
		t.Fatalf("progress did not end the stall: stalled=%v dropped=%d observed=%d", capture.stalled, capture.droppedBytes, capture.observedThrough)
	}
}
