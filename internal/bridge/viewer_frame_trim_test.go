package bridge

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTrimFramePageBytesCutsAtBudgetAndResumesAfterLastFrame(t *testing.T) {
	frame := func(seq int64, size int) seam.ConversationFrame {
		f := seam.ConversationFrame{Payload: make([]byte, size)}
		f.ConversationSequence = seq
		return f
	}
	page := seam.ConversationFramePage{Frames: []seam.ConversationFrame{frame(3, 40), frame(4, 40), frame(5, 40)}, ThroughSequence: 5}
	trimFramePageBytes(&page, 100)
	if len(page.Frames) != 2 || page.ThroughSequence != 4 || !page.HasMore {
		t.Fatalf("trimmed page = %d frames through %d has_more %v", len(page.Frames), page.ThroughSequence, page.HasMore)
	}
	big := seam.ConversationFramePage{Frames: []seam.ConversationFrame{frame(7, 500), frame(8, 10)}, ThroughSequence: 8}
	trimFramePageBytes(&big, 100)
	if len(big.Frames) != 1 || big.ThroughSequence != 7 {
		t.Fatalf("one oversized frame must still go out alone: %d frames through %d", len(big.Frames), big.ThroughSequence)
	}
	fits := seam.ConversationFramePage{Frames: []seam.ConversationFrame{frame(1, 10), frame(2, 10)}, ThroughSequence: 9}
	trimFramePageBytes(&fits, 100)
	if len(fits.Frames) != 2 || fits.ThroughSequence != 9 || fits.HasMore {
		t.Fatal("a page within budget must be left alone")
	}
}
