package dagcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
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
	mu        sync.Mutex
	inFlight  map[seam.OpaqueID]struct{}
	delivered map[seam.OpaqueID]string // attempt -> the response the child's stop returned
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
		if f.delivered == nil || len(f.delivered) >= 4096 {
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
func (s *Service) actFirst(ctx context.Context, c seam.DAGTaskCommand, arrived time.Time, onQualified func()) (dag.StopDecision, error) {
	decision, targets, err := s.cfg.Store.PrepareStop(ctx, c)
	if err != nil {
		return dag.StopDecision{}, err
	}
	onQualified()
	if s.cfg.MessageRegistryReady != nil && !s.cfg.MessageRegistryReady() {
		s.cfg.Logger.Info("DAG stop saving startup fence", "module", "dag", "receipt", true,
			"run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
			"child_targets", len(targets), "cause", "message_registry_not_started", "decided_ms", time.Since(arrived).Milliseconds())
		return decision, nil
	}
	if len(targets) == 0 {
		s.cfg.Logger.Info("DAG stop saving fence without child delivery", "module", "dag", "receipt", true,
			"run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
			"cause", "no_qualified_child_target", "decided_ms", time.Since(arrived).Milliseconds())
		return decision, nil
	}
	s.cfg.Logger.Info("DAG stop acting first", "module", "dag", "receipt", true, "run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
		"live_attempts", len(targets), "decided_ms", time.Since(arrived).Milliseconds(), "effect", "live children are asked to stop before the fence is saved")
	var wg sync.WaitGroup
	for _, w := range targets {
		if !s.flight.begin(w.AttemptID) {
			s.cfg.Logger.Info("DAG stop already in progress for attempt", "module", "dag", "receipt", true, "run_id", w.RunID, "attempt_id", w.AttemptID, "command_id", c.CommandID, "via", "act_first")
			continue
		}
		wg.Add(1)
		go func(w dag.CancelWork) {
			defer wg.Done()
			s.deliverStop(w, "act_first")
		}(w)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(actFirstWait):
		s.cfg.Logger.Warn("DAG stop still being delivered; saving the fence now", "module", "dag", "run_id", c.RunID, "command_id", c.CommandID, "waited_ms", actFirstWait.Milliseconds(),
			"effect", "the stops keep running; the background sweep records their responses")
	case <-ctx.Done():
	}
	return decision, nil
}

// deliverStop asks one attempt's child to stop, and a running operation to cancel. It
// returns the response to record, stopDeliveryPending, or an error.
// The caller already holds the attempt's flight slot; it is released here.
func (s *Service) deliverStop(w dag.CancelWork, via string) (response string, err error) {
	started := time.Now()
	var operation seam.OpaqueID
	childCommand := stopCommandID(w.AttemptID)
	ctx, cancel := context.WithTimeout(s.ctx, deliverBudget)
	defer cancel()
	defer func() {
		settledResponse := response
		if response == stopDeliveryPending {
			settledResponse = ""
		}
		s.flight.end(w.AttemptID, settledResponse)
		attrs := []any{"module", "dag", "receipt", true, "run_id", w.RunID, "task_id", w.TaskID, "attempt_id", w.AttemptID, "work_origin_id", w.WorkOriginID,
			"command_id", w.CommandID, "child_stop_command_id", childCommand, "operation_id", operation,
			"via", via, "response", response, "elapsed_ms", time.Since(started).Milliseconds(), "cause", errCause(err)}
		key := "cancel:" + string(w.AttemptID)
		if err != nil {
			s.cancelRecoverFailing.Fail(s.cfg.Logger, slog.LevelWarn, key, errCause(err), "DAG stop not delivered to attempt",
				append(attrs, "effect", "repeated in the background at backoff until it is recorded")...)
			if s.ctx.Err() == nil {
				s.book.armCancelRetry()
			}
			return
		}
		if response == stopDeliveryPending {
			s.cfg.Logger.Info("DAG stop delivery pending", append(attrs, "effect", "the child admission owns delivery; the response stays pending and is checked again")...)
			if s.ctx.Err() == nil {
				s.book.armCancelRetry()
			}
			return
		}
		s.cfg.Logger.Info("DAG stop delivered to attempt", append(attrs, "effect", "the child was asked to stop")...)
		s.cancelRecoverFailing.Recover(s.cfg.Logger, key, "DAG stop delivered to attempt after earlier failures")
	}()
	producer, err := s.cfg.Store.OpenStopTargetProducer(ctx, s.ctx, w)
	if err != nil {
		return "", err
	}
	reply, err := s.cfg.Conversations.StopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: childCommand, ChildWorkOriginID: w.WorkOriginID, ProducerRevision: 1})
	if err != nil {
		return "", err
	}
	switch reply.Disposition {
	case stopDeliveryPending:
		return stopDeliveryPending, nil
	case "stopped":
		if reply.Stop == nil {
			return "", errors.New("the child stop returned no receipt")
		}
		x := reply.Stop
		operation = x.OperationID
		_, err = s.cfg.Conversations.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: captureCommandID(w.AttemptID), ChildWorkOriginID: w.WorkOriginID, ProducerRevision: 1,
			Source: seam.ChildResultSource{Kind: "unadmitted_stop", OperationID: x.OperationID, ReceiptID: x.ReceiptID}})
		if err != nil {
			return "", err
		}
		return "stopped_before_admission", nil
	case "already_finished":
		if reply.Invocation == nil || reply.Invocation.WorkOriginID != w.WorkOriginID || reply.Invocation.Accepted.OperationID == "" ||
			reply.Invocation.Result == nil || reply.Invocation.Result.OperationID != reply.Invocation.Accepted.OperationID {
			return "", errors.New("the child stop returned no qualified terminal invocation")
		}
		operation = reply.Invocation.Accepted.OperationID
		return string(seam.CompletedBeforeCancel), nil
	case "cancel_requested":
		if reply.Invocation == nil || reply.WorkStop == nil || reply.Invocation.WorkOriginID != w.WorkOriginID ||
			reply.WorkStop.WorkOriginID != w.WorkOriginID || reply.WorkStop.LatestOperationID == "" ||
			reply.WorkStop.LatestOperationID != reply.Invocation.Accepted.OperationID || reply.WorkStop.InvocationSequence != reply.Invocation.Sequence {
			return "", errors.New("the child stop returned no matching latest operation to cancel")
		}
		operation = reply.Invocation.Accepted.OperationID
		outcome, cancelErr := s.cfg.Messages.Cancel(ctx, operation)
		if cancelErr != nil {
			return "", cancelErr
		}
		if outcome == seam.CancelNotFound {
			if result := reply.Invocation.Result; result != nil && result.OperationID == operation {
				return string(seam.CompletedBeforeCancel), nil
			}
			return "", errors.New("the message authority did not find the exact child operation")
		}
		return string(outcome), nil
	}
	return "", fmt.Errorf("the child stop returned an unknown disposition %q", reply.Disposition)
}

func errCause(err error) string {
	if err == nil {
		return ""
	}
	return cause(err)
}

// recoverPendingCancel starts the background sweep of saved cancels that have no
// recorded response. It only starts a goroutine, so the executor's per-run pass never
// waits on a stop; a sweep already running is asked to go round again.
func (s *Service) recoverPendingCancel() {
	if !s.sweeping.CompareAndSwap(false, true) {
		s.sweepAgain.Store(true)
		return
	}
	go func() {
		defer s.sweeping.Store(false)
		for {
			s.sweepAgain.Store(false)
			s.sweepPendingCancels()
			if s.ctx.Err() != nil || !s.sweepAgain.Load() {
				return
			}
		}
	}()
}

// sweepPendingCancels repeats every saved cancel that has no recorded response, each on its
// own goroutine, and records the responses. A failure arms the backoff retry; an empty
// sweep disarms it.
func (s *Service) sweepPendingCancels() {
	pending, err := s.cfg.Store.PendingCancelsAll(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.cancelRecoverFailing.Fail(s.cfg.Logger, slog.LevelWarn, "cancel_sweep", cause(err), "DAG cancellation sweep could not list pending cancels", "cause", cause(err),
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
		go s.recordStop(w)
	}
}

// recordStop delivers (or reuses the response a Stop already got) and records the
// response against the saved cancel.
func (s *Service) recordStop(w dag.CancelWork) {
	response := s.flight.response(w.AttemptID)
	if response != "" {
		s.flight.end(w.AttemptID, "")
	} else {
		var err error
		if response, err = s.deliverStop(w, "background"); err != nil || response == stopDeliveryPending {
			return // deliverStop armed the retry
		}
	}
	if err := s.cfg.Store.RecordCancelResponse(s.ctx, w.RunID, w.AttemptID, w.CommandID, response); err != nil {
		s.cfg.Logger.Warn("DAG cancel response not recorded", "module", "dag", "run_id", w.RunID, "attempt_id", w.AttemptID, "response", response, "cause", cause(err),
			"effect", "the stop was delivered; recording is retried at backoff")
		s.book.armCancelRetry()
		return
	}
	s.cfg.Logger.Info("DAG cancellation request observed", "receipt", true, "run_id", w.RunID, "task_id", w.TaskID, "attempt_id", w.AttemptID,
		"work_origin_id", w.WorkOriginID, "request_response", response)
	s.signal("cancel_progress", false)
}
