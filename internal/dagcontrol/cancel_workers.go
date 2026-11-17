package dagcontrol

import (
	"errors"
	"fmt"
	"sync"
)

// A fixed process-wide pool prevents repeated Service recreation from
// creating unbounded blocked callback goroutines. Queued Services are hints;
// the root-scoped action registry remains the source of truth.
const cancelWorkerCount = 4
const cancelWorkersPerService = 2

var errCancelWorkerCapacity = errors.New("dagcontrol: cancellation worker capacity is full")

var cancellationWorkers = struct {
	once sync.Once
	wake chan *Service
	// waiting are the services whose recovery found every worker busy. A
	// worker that finishes runs their recovery: nothing waits on a clock.
	mu      sync.Mutex
	waiting map[*Service]struct{}
}{wake: make(chan *Service, cancelWorkerCount)}

// scheduleCancelRecovery hands this service's pending cancellations to a
// worker. When every worker is busy it returns errCancelWorkerCapacity and the
// request is kept: the next worker to finish starts it.
func (s *Service) scheduleCancelRecovery() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	for {
		n := s.cancelWorkers.Load()
		if n >= cancelWorkersPerService {
			awaitCancelWorker(s)
			return errCancelWorkerCapacity
		}
		if s.cancelWorkers.CompareAndSwap(n, n+1) {
			break
		}
	}
	cancellationWorkers.once.Do(func() {
		for i := 0; i < cancelWorkerCount; i++ {
			go cancelWorker()
		}
	})
	select {
	case cancellationWorkers.wake <- s:
		return nil
	default:
		s.cancelWorkers.Add(-1)
		awaitCancelWorker(s)
		return errCancelWorkerCapacity
	}
}

func awaitCancelWorker(s *Service) {
	cancellationWorkers.mu.Lock()
	if cancellationWorkers.waiting == nil {
		cancellationWorkers.waiting = make(map[*Service]struct{})
	}
	cancellationWorkers.waiting[s] = struct{}{}
	cancellationWorkers.mu.Unlock()
}

// cancelWorkerFreed runs, on the worker that just finished, the recoveries
// that were asked for while every worker was busy.
func cancelWorkerFreed() {
	cancellationWorkers.mu.Lock()
	waiting := cancellationWorkers.waiting
	cancellationWorkers.waiting = nil
	cancellationWorkers.mu.Unlock()
	for s := range waiting {
		if s.ctx.Err() == nil {
			_ = s.scheduleCancelRecovery() // still busy: kept for the next worker to finish
		}
	}
}

func cancelWorker() {
	for s := range cancellationWorkers.wake {
		func() {
			defer s.cancelWorkers.Add(-1)
			defer func() {
				if value := recover(); value != nil {
					// The effect owner keeps its entered phase. A logger must not
					// kill a shared worker or expose an arbitrary panic value.
					func() {
						defer func() { _ = recover() }()
						s.cfg.Logger.Error("DAG cancellation callback panicked", "module", "dag", "panic_type", fmt.Sprintf("%T", value), "effect", "inspect the retained action phase before retrying")
					}()
				}
			}()
			if s.ctx.Err() == nil {
				s.runPendingCancel()
			}
		}()
		cancelWorkerFreed()
	}
}
