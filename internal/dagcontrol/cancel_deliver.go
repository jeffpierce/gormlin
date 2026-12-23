package dagcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Stop acts first and records after. stop_run and cancel ask each live
// attempt's child to stop (and its running operation to cancel) before the
// fence is saved, each on its own goroutine, so one slow child or another run's
// reconcile pass never delays another stop. The saved fence lists the same
// attempts as pending cancels; the background sweep repeats any stop that did
// not finish and records its response. There is no phase ledger and no capacity
// refusal: asking a child to stop twice is harmless.
const (
	// actFirstWait is how long a Stop waits for the stops it started before it saves the fence anyway.
	actFirstWait = 1500 * time.Millisecond
	// deliverBudget bounds one stop delivery; a longer one is left to the background sweep.
	deliverBudget       = 2 * time.Minute
	stopDeliveryPending = "stop_requested"
)

// cancelFlight is the stops in progress, so the background sweep never starts a second
// delivery for an attempt the Stop already started, and the response a Stop got is kept
// for the sweep to record.
type cancelFlight struct {
	mu            sync.Mutex
	inFlight      map[seam.OpaqueID]struct{}
	delivered     map[seam.OpaqueID]string // attempt -> the response the child's stop returned, until the run file holds it
	stopChildWork func(context.Context, *conversation.WorkProducer, seam.ChildStopCommand) (seam.WorkerRosterStopReply, error)
}

func (f *cancelFlight) begin(attempt seam.OpaqueID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, busy := f.inFlight[attempt]; busy {
		return false
	}
	if f.inFlight == nil {
		f.inFlight = make(map[seam.OpaqueID]struct{})
	}
	f.inFlight[attempt] = struct{}{}
	return true
}

func (f *cancelFlight) end(attempt seam.OpaqueID, response string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.inFlight, attempt)
	if response != "" {
		if f.delivered == nil {
			f.delivered = make(map[seam.OpaqueID]string)
		}
		f.delivered[attempt] = response
	}
}

func (f *cancelFlight) response(attempt seam.OpaqueID) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.delivered[attempt]
}

// drop forgets a response the saved run holds, or that no saved cancel waits for.
func (f *cancelFlight) drop(attempt seam.OpaqueID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.delivered, attempt)
}

func stopCommandID(attempt seam.OpaqueID) seam.OpaqueID {
	sum := sha256.Sum256([]byte("gormlin.dag.stop.v1:" + string(attempt)))
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

func captureCommandID(attempt seam.OpaqueID) seam.OpaqueID {
	sum := sha256.Sum256([]byte("gormlin.dag.capture.v1:" + string(attempt)))
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

// actFirst is the first step of stop_run and cancel: qualify the caller, then ask
// every live attempt to stop, waiting at most actFirstWait. A refusal here is the
// refusal ControlDAG would give, and nothing was stopped.
func (s *Service) actFirst(ctx context.Context, c seam.DAGTaskCommand, arrived time.Time, onQualified func()) (dag.StopDecision, stopDelivery, error) {
	decision, targets, err := s.cfg.Store.PrepareStop(ctx, c)
	if err != nil {
		return dag.StopDecision{}, stopDelivery{}, err
	}
	onQualified()
	// These facts were four Info lines and one Warn; they are fields on the control's unit event now.
	unit := diag.UnitFrom(ctx)
	unit.Set("child_targets", len(targets))
	unit.Set("decided_ms", time.Since(arrived).Milliseconds())
	if s.cfg.MessageRegistryReady != nil && !s.cfg.MessageRegistryReady() {
		unit.Set("stop_path", stopPathStartupFence) // the message registry is not started: save the fence directly
		return decision, stopDelivery{path: stopPathStartupFence}, nil
	}
	if len(targets) == 0 {
		unit.Set("stop_path", stopPathNoChildTarget)
		return decision, stopDelivery{path: stopPathNoChildTarget}, nil
	}
	unit.Set("stop_path", stopPathActFirst) // live children are asked to stop before the fence is saved
	delivery := stopDelivery{path: stopPathActFirst, done: make(chan struct{})}
	var wg sync.WaitGroup
	for _, w := range targets {
		if !s.flight.begin(w.AttemptID) {
			unit.Count("stops_already_in_flight", 1)
			continue
		}
		wg.Add(1)
		if !s.background.start(func() {
			defer wg.Done()
			s.deliverStop(w, "act_first")
		}) {
			wg.Done()
			s.flight.end(w.AttemptID, "")
			delivery.deferred++ // the control's unit event reports it once the fence outcome is known (control_settle.go)
			continue
		}
		unit.Count("stops_started", 1)
		delivery.started++
		delivery.asked = append(delivery.asked, w.AttemptID)
	}
	go func() { wg.Wait(); close(delivery.done) }()
	select {
	case <-delivery.done:
	case <-time.After(actFirstWait):
		noteActFirstWaitExceeded(unit)
	case <-ctx.Done():
	}
	return decision, delivery, nil
}

// dropUnsaved runs once the store has answered the stop. A stop it saved no
// cancel for (the run was already over, or the cancel already has its response)
// leaves a response the sweep never records, so it is dropped here.
func (s *Service) dropUnsaved(run seam.OpaqueID, delivery stopDelivery) {
	if len(delivery.asked) == 0 {
		return
	}
	s.background.start(func() {
		<-delivery.done
		for _, attempt := range delivery.asked {
			if waiting, err := s.cancelWaits(run, attempt); err != nil || !waiting {
				s.flight.drop(attempt)
			}
		}
	})
}

// cancelWaits reports whether a saved cancel of the attempt has no response yet.
func (s *Service) cancelWaits(run, attempt seam.OpaqueID) (bool, error) {
	pending, err := s.cfg.Store.PendingCancels(s.ctx, run)
	return slices.ContainsFunc(pending, func(w dag.CancelWork) bool { return w.AttemptID == attempt }), err
}

func errCause(err error) string {
	if err == nil {
		return ""
	}
	return causeKey(err)
}

// recoverPendingCancel starts the background sweep of saved cancels that have no
// recorded response. It only starts a goroutine, so the executor's per-run pass never
// waits on a stop; a sweep already running is asked to go round again.
func (s *Service) recoverPendingCancel() {
	if !s.sweeping.CompareAndSwap(false, true) {
		s.sweepAgain.Store(true)
		return
	}
	if !s.background.start(func() {
		defer s.sweeping.Store(false)
		for {
			s.sweepAgain.Store(false)
			s.sweepPendingCancels()
			if s.ctx.Err() != nil || !s.sweepAgain.Load() {
				return
			}
		}
	}) {
		s.sweeping.Store(false) // closing: the saved cancels are swept at the next start
	}
}

// sweepPendingCancels repeats every saved cancel that has no recorded response, each on its
// own goroutine, and records the responses. A failure arms the backoff retry; an empty
// sweep disarms it.
func (s *Service) sweepPendingCancels() {
	pending, err := s.cfg.Store.PendingCancelsAll(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.cancelRecoverFailing.Fail(s.cfg.Logger, slog.LevelWarn, "cancel_sweep", causeKey(err), "DAG cancellation sweep could not list pending cancels", causeAttr(err),
				"effect", "retried at backoff")
			s.book.armCancelRetry()
		}
		return
	}
	if len(pending) == 0 {
		s.book.disarmCancel()
		s.cancelRecoverFailing.Recover(s.cfg.Logger, "cancel_sweep", "DAG cancellation sweep is available")
		return
	}
	for _, w := range pending {
		if !s.flight.begin(w.AttemptID) {
			continue // a stop for this attempt is already running; its response is recorded by a later sweep
		}
		if !s.background.start(func() { s.recordStop(w) }) {
			s.flight.end(w.AttemptID, "")
			s.noteSweepStopNotStarted(w)
		}
	}
}

// recordStop delivers (or reuses the response a Stop already got) and records the
// response against the saved cancel.
func (s *Service) recordStop(w dag.CancelWork) {
	response := s.flight.response(w.AttemptID)
	if response != "" {
		s.flight.end(w.AttemptID, "")
	} else {
		// The sweep's list may be older than the record: a response recorded since
		// has left the map, and its child is not asked again. One listed as
		// answered is a stop a restart lost: its child has to be asked again.
		if w.Answered == "" {
			if waiting, err := s.cancelWaits(w.RunID, w.AttemptID); err == nil && !waiting {
				s.flight.end(w.AttemptID, "")
				return
			}
		}
		var err error
		if response, err = s.deliverStop(w, "background"); err != nil || response == stopDeliveryPending {
			return // deliverStop armed the retry
		}
	}
	if w.Answered != "" {
		s.cfg.Logger.Info("DAG stop repeated after a restart", "module", "dag", "receipt", true, "run_id", w.RunID, "task_id", w.TaskID, "attempt_id", w.AttemptID,
			"work_origin_id", w.WorkOriginID, "recorded_response", w.Answered, "request_response", response, "cause", "restart_before_result_captured", "effect", "the open task ends as cancelled")
		s.signal("cancel_progress", false)
		return
	}
	if err := s.cfg.Store.RecordCancelResponse(s.ctx, w.RunID, w.AttemptID, w.CommandID, response); err != nil {
		s.cfg.Logger.Warn("DAG cancel response not recorded", "module", "dag", "run_id", w.RunID, "attempt_id", w.AttemptID, "response", response, causeAttr(err),
			"effect", "the stop was delivered; recording is retried at backoff")
		s.book.armCancelRetry()
		return
	}
	s.flight.drop(w.AttemptID)
	s.cfg.Logger.Info("DAG cancellation request observed", "receipt", true, "run_id", w.RunID, "task_id", w.TaskID, "attempt_id", w.AttemptID,
		"work_origin_id", w.WorkOriginID, "request_response", response)
	s.signal("cancel_progress", false)
}

// noteSweepStopNotStarted records a sweep stop the closing Service did not
// start. The sweep listed it from the saved cancels without a response, so it is
// already durable and the next start's sweep delivers it: detail, not a problem.
func (s *Service) noteSweepStopNotStarted(w dag.CancelWork) {
	s.cfg.Logger.Debug("DAG sweep stop not started while the service closes", "module", "dag", "run_id", w.RunID, "attempt_id", w.AttemptID,
		"cause", "service_closing", "effect", "the saved cancel is swept again at the next start")
}
