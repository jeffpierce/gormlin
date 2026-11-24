package dagcontrol

import (
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Queue ownership is durable in the run. This table only coalesces host wakes
// while one worker handles the same saved command in this process.
type queuedRetryFlights struct {
	mu     sync.Mutex
	active map[dag.QueuedRetryKey]struct{}
	closed bool
	done   sync.WaitGroup
}

func (f *queuedRetryFlights) begin(key dag.QueuedRetryKey) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.active[key]; f.closed || exists {
		return false
	}
	if f.active == nil {
		f.active = make(map[dag.QueuedRetryKey]struct{})
	}
	f.active[key] = struct{}{}
	f.done.Add(1)
	return true
}

func (f *queuedRetryFlights) finish(key dag.QueuedRetryKey) {
	f.mu.Lock()
	delete(f.active, key)
	f.mu.Unlock()
	f.done.Done()
}

func (f *queuedRetryFlights) closeAndWait() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.done.Wait()
}

// Called by discovery after boot and on run changes. Provisioning and any
// storage recovery stay off the serial discovery pass and the command route.
func (s *Service) startQueuedRetries(runID seam.OpaqueID) {
	for _, key := range s.cfg.Store.PublishedRetryKeys(runID) {
		s.startQueuedRetry(key)
	}
}

func (s *Service) startQueuedRetry(key dag.QueuedRetryKey) {
	if s.ctx.Err() != nil || !s.queuedRetries.begin(key) {
		return
	}
	go func() {
		defer s.queuedRetries.finish(key)
		if s.cfg.Ready != nil {
			select {
			case <-s.ctx.Done():
				return
			case <-s.cfg.Ready:
			}
		}
		s.runQueuedRetry(key)
	}()
}

func (s *Service) runQueuedRetry(key dag.QueuedRetryKey) {
	delay := time.Second
	var loggedCause string
	for s.ctx.Err() == nil {
		err := s.cfg.Store.ExecuteQueuedRetry(s.ctx, key)
		if err == nil || s.ctx.Err() != nil {
			return
		}
		keys, readErr := s.cfg.Store.PendingRetryKeys(key.RunID)
		if readErr == nil && !slices.Contains(keys, key) {
			return // the attempt reservation or its recorded outcome owns the work now
		}
		currentCause := cause(err)
		if currentCause != loggedCause {
			loggedCause = currentCause
			s.cfg.Logger.Info("DAG queued retry waiting", "module", "dag", "receipt", true, "run_id", key.RunID, "task_id", key.TaskID,
				"command_id", key.CommandID, "cause", currentCause, "detail", causeDetail(err), "retry_in", delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			delay = min(2*delay, 30*time.Second)
		}
	}
}
