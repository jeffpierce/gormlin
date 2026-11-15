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
}{wake: make(chan *Service, cancelWorkerCount)}

func (s *Service) scheduleCancelRecovery() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	for {
		n := s.cancelWorkers.Load()
		if n >= cancelWorkersPerService {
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
		return errCancelWorkerCapacity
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
	}
}
