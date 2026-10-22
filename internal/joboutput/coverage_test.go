package joboutput

import (
	"strings"
	"testing"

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

func TestOfferKeepsByteBoundAndRecordsOverflow(t *testing.T) {
	capture := &capture{wake: make(chan struct{}, 1), lossReasons: map[string]bool{}}
	capture.Offer(seam.JobStdout, make([]byte, seam.JobOutputQueueBytes+1))
	if capture.queueBytes > seam.JobOutputQueueBytes || capture.droppedBytes != 1 || !capture.lossReasons[lossQueue] {
		t.Fatalf("queue bound/loss receipt mismatch: queued=%d dropped=%d reasons=%v", capture.queueBytes, capture.droppedBytes, capture.lossReasons)
	}
}
