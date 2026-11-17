package bridge

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type similarityPushSink struct {
	mu     sync.Mutex
	scopes []string
}

func (s *similarityPushSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic != seam.StateTopicPalaceSimilarity {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopes = append(s.scopes, scope)
}

func (s *similarityPushSink) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.scopes)
}

// A similarity calculation pushes palace.similarity, scoped by its operation id,
// when Stop moves it and when it completes, fails or is cancelled. A read, a
// repeated Stop and a release push nothing. No provider or socket is used.
func TestSimilarityTaskPushesEachMove(t *testing.T) {
	sink := &similarityPushSink{}
	owner := &similarityTasks{items: make(map[string]*similarityTask), sink: sink}
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()

	done, _, _ := owner.reserve(parent, "done")
	owner.observe("done", "read")
	if got := sink.seen(); len(got) != 0 {
		t.Fatalf("a read pushed: %v", got)
	}
	owner.finish("done", done, &seam.PalaceSimilarityNeighborsReply{Database: "test"}, nil, nil)
	if got := sink.seen(); !slices.Equal(got, []string{"done"}) {
		t.Fatalf("completion pushes = %v, want [done]", got)
	}

	stopped, _, _ := owner.reserve(parent, "stopped")
	owner.observe("stopped", "stop")
	owner.observe("stopped", "stop")
	if got := sink.seen(); !slices.Equal(got, []string{"done", "stopped"}) {
		t.Fatalf("stop pushes = %v, want one for stopped", got)
	}
	owner.finish("stopped", stopped, nil, nil, context.Canceled)
	if got := sink.seen(); !slices.Equal(got, []string{"done", "stopped", "stopped"}) {
		t.Fatalf("cancellation pushes = %v, want a second for stopped", got)
	}

	failed, _, _ := owner.reserve(parent, "failed")
	owner.finish("failed", failed, nil, nil, errors.New("cohort unavailable"))
	owner.observe("failed", "release")
	if got := sink.seen(); !slices.Equal(got, []string{"done", "stopped", "stopped", "failed"}) {
		t.Fatalf("failure pushes = %v, want one for failed and none for its release", got)
	}
}
