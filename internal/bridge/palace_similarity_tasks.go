package bridge

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Similarity tasks are process-local observations; they do not own Palace
// bytes. Expiry retires only finished observations, never live computation.
const similarityTerminalLifetime = 10 * time.Minute

type similarityTask struct {
	result    seam.PalaceSimilarityTaskReply
	cancel    context.CancelFunc
	stopEpoch func() bool
}
type similarityTasks struct {
	mu    sync.Mutex
	items map[string]*similarityTask
	// sink tells the page that a calculation moved (palace.similarity, scoped by
	// the operation id): Stop took effect, or it completed, failed or was cancelled.
	sink seam.StateChangeSink
}

func (r *Router) taskOwner() *similarityTasks {
	r.similarityOnce.Do(func() {
		r.similarityTasks = &similarityTasks{items: make(map[string]*similarityTask), sink: r.StateChanges()}
	})
	return r.similarityTasks
}

// changed pushes palace.similarity for one operation; call it after t.mu is released.
func (t *similarityTasks) changed(id string) {
	if t.sink != nil {
		t.sink.Changed(seam.StateTopicPalaceSimilarity, id, 0)
	}
}

func (t *similarityTasks) reserve(parent context.Context, id string) (*similarityTask, context.Context, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.items[id]; exists {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	item := &similarityTask{result: seam.PalaceSimilarityTaskReply{OperationID: id, State: "working"}, cancel: cancel}
	t.items[id] = item
	// The work epoch owns all its observations; teardown cancels and removes
	// them even if the page disconnects without releasing a result.
	item.stopEpoch = context.AfterFunc(parent, func() { t.retire(id, item) })
	return item, ctx, true
}

func (t *similarityTasks) retire(id string, item *similarityTask) {
	t.mu.Lock()
	if t.items[id] == item {
		delete(t.items, id)
		item.cancel()
		if item.stopEpoch != nil {
			item.stopEpoch()
		}
	}
	t.mu.Unlock()
}

func (t *similarityTasks) finish(id string, item *similarityTask, n *seam.PalaceSimilarityNeighborsReply, s *seam.PalaceSimilarityStatsReply, err error) {
	t.mu.Lock()
	if t.items[id] != item {
		t.mu.Unlock()
		return
	}
	switch {
	case err == nil:
		item.result.State, item.result.Neighbors, item.result.Stats = "complete", n, s
	case errors.Is(err, context.Canceled):
		item.result.State, item.result.ErrorCode, item.result.ErrorMessage = "cancelled", string(seam.CodeCancelled), "Similarity calculation was cancelled."
	default:
		item.result.State, item.result.ErrorCode, item.result.ErrorMessage = "failed", string(typedCode(err, seam.CodeRouteUnavailable)), similarityFailureMessage(err)
	}
	item.cancel()
	t.mu.Unlock()
	t.changed(id)
	time.AfterFunc(similarityTerminalLifetime, func() { t.retire(id, item) })
}

func similarityFailureMessage(err error) string {
	var value seam.TypedError
	if errors.As(err, &value) && value.Message != "" {
		return value.Message
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.Message != "" {
		return pointer.Message
	}
	return "Similarity calculation could not be completed. Refresh to retry."
}

func (t *similarityTasks) observe(id, action string) (seam.PalaceSimilarityTaskReply, bool) {
	result, found, stopping := t.look(id, action)
	if stopping {
		t.changed(id)
	}
	return result, found
}

// look answers observe under the lock; stopping reports that Stop moved a working calculation.
func (t *similarityTasks) look(id, action string) (_ seam.PalaceSimilarityTaskReply, _ bool, stopping bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	item := t.items[id]
	if item == nil {
		return seam.PalaceSimilarityTaskReply{}, false, false
	}
	switch action {
	case "stop":
		if item.result.State == "working" {
			item.result.State = "stopping"
			item.cancel()
			stopping = true
		}
	case "release":
		if item.result.State == "working" || item.result.State == "stopping" {
			return seam.PalaceSimilarityTaskReply{OperationID: id, State: "active"}, true, false
		}
		result := item.result
		delete(t.items, id)
		item.cancel()
		if item.stopEpoch != nil {
			item.stopEpoch()
		}
		return result, true, false
	}
	return item.result, true, stopping
}
