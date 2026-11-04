package computeruse

import (
	"context"
	"errors"
	"time"
)

func (s *Service) stopFromIndicator(reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.Stop(ctx, reason); err != nil {
		s.log.Error("computer cleanup failed", "module", "computer", "cause_type", err.Error())
	}
}

func (s *Service) Stop(ctx context.Context, reason string) error {
	done := s.requestStop(reason)
	if done == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stopErr
	}
}

// RequestStop revokes synchronously. UI Stop is never admitted through a queue
// or a recovery-slot limit; repeated calls share the one cleanup worker.
func (s *Service) RequestStop(reason string) {
	s.requestStop(reason)
}

func (s *Service) requestStop(reason string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Status != "active" && s.state.Status != "stopping" {
		return s.stopDone
	}
	if latest := s.state.Owner.HumanInput; latest != nil {
		s.state.Owner.HumanInputID = latest()
	}
	if reason == "operator_stop" || reason == "operator_escape" {
		s.revoked[s.state.Owner.OperationID] = revocation{done: s.operationDone, humanInputID: s.state.Owner.HumanInputID}
		s.state.Reason = reason
	}
	if s.state.Status == "active" {
		s.state.Status = "stopping"
		s.state.Reason = reason
		s.state.UpdatedAt = time.Now().UTC()
		s.stateChanged()
		s.cancel() // revoke before all potentially blocking work below
		state := s.state
		go s.finishStop(state)
	}
	return s.stopDone
}

func (s *Service) finishStop(state State) {
	_ = s.indicator.Update(state)
	<-s.slot
	defer func() { s.slot <- struct{}{} }()
	s.mu.Lock()
	var cleanup *Request
	if pending := s.pendingInput; pending != nil {
		recipe, recipeErr := cleanupRecipe(*pending)
		if recipeErr == nil {
			cleanup = &recipe
		}
	}
	inputUncertain := s.inputUncertain
	sessionID := s.state.SessionID
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	response := Response{OK: true}
	var err error
	if cleanup == nil {
		if recipe, found, loadErr := s.loadCleanupIntent(ctx, sessionID); loadErr != nil {
			err = loadErr
		} else if found {
			cleanup = &recipe
		}
	}
	if cleanup != nil {
		response, err = s.backend.Execute(ctx, *cleanup)
	} else if inputUncertain && err == nil {
		err = errors.New("cleanup_intent_missing")
		response = Response{Cause: "cleanup_intent_missing"}
	}
	cancel()
	if err == nil && !response.OK {
		err = errors.New(response.Cause)
	}
	cleanupConfirmed := cleanup != nil && err == nil && response.OK && !response.CleanupUnconfirmed
	hideErr := s.indicator.Hide()
	err = errors.Join(err, hideErr)
	s.mu.Lock()
	state = s.state
	workerUncertain := s.workerUncertain
	cleanupConfirmed = cleanupConfirmed && !workerUncertain
	uncertain := inputUncertain && !cleanupConfirmed
	state.Status = "stopped"
	state.CanStop = false
	if err != nil {
		state.Status = "failed"
		state.Reason = "input_cleanup_or_indicator_unconfirmed"
	}
	if uncertain {
		state.Status = "failed"
		state.Reason = "native_input_cleanup_unconfirmed"
		err = errors.Join(err, errors.New(state.Reason))
	}
	if workerUncertain {
		state.Status = "failed"
		state.Reason = "native_worker_cleanup_unconfirmed"
		err = errors.Join(err, errors.New(state.Reason))
	}
	state.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	receiptErr := s.recordWithCleanup("session_stopped", state, response, 0, cleanupConfirmed)
	err = errors.Join(err, receiptErr)
	s.mu.Lock()
	if receiptErr == nil && cleanupConfirmed {
		s.pendingInput = nil
		s.inputUncertain = false
	}
	if receiptErr != nil {
		state.Status = "failed"
		state.Reason = "cleanup_receipt_unavailable"
	}
	s.state = state
	s.stateChanged()
	s.stopErr = err
	close(s.stopDone)
	s.mu.Unlock()
}
