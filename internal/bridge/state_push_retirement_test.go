package bridge

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStatePublisherTryChangedFencesRetirement(t *testing.T) {
	p := newStatePublisher(&pushChannel{}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	t.Cleanup(p.Close)
	// Keep the enqueued record available for inspection independently of the
	// normal coalescing timer; retirement is the boundary under test here.
	p.mu.Lock()
	p.running = true
	p.mu.Unlock()
	if !p.TryChanged(seam.StateTopicLocalModels, "operation-1", 7) {
		t.Fatal("live publisher refused an invalidation")
	}
	p.mu.Lock()
	entry, present := p.pending[stateKey{topic: seam.StateTopicLocalModels, scope: "operation-1"}]
	p.mu.Unlock()
	if !present || entry.revision != 7 {
		t.Fatal("accepted invalidation was not enqueued with its scope and revision")
	}
	p.Stop()
	if p.TryChanged(seam.StateTopicLocalModels, "operation-2", 8) {
		t.Fatal("retired publisher reported a new invalidation accepted")
	}
	// The original void interface remains safe for existing state producers.
	p.Changed(seam.StateTopicLocalModels, "operation-3", 9)
}
