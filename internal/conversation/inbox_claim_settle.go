package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// claimSettleBackoff spaces the background writer's retries. A package value so
// a test can shorten it; claimSettleWG lets a test wait for the writer.
var (
	claimSettleBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	claimSettleWG      sync.WaitGroup
)

// inboxClaimOwesFacts reports what the transcript record of a claim still
// lacks: a claim fact never written, or the abort fact of a claim that was
// undone. An undone claim owes an abort for every step whose claim write
// began, including one that panicked after its line may have landed; an
// abort with no claim before it is ignored by recovery (inboxClaimHistory).
func inboxClaimOwesFacts(a *inboxClaimAttempt) bool {
	for _, step := range a.steps {
		if (!step.claimed && !a.abortOwed) || (a.abortOwed && step.attempted && !step.aborted) {
			return true
		}
	}
	return false
}

// startInboxClaimSettle writes the transcript record of a claim off the
// request path. Caller holds f.mu.
func (s *Store) startInboxClaimSettle(f *flightMemory, a *inboxClaimAttempt) {
	if a.settling || !inboxClaimOwesFacts(a) {
		return
	}
	a.settling = true
	claimSettleWG.Add(1)
	go s.settleInboxClaimFacts(f, a)
}

func (s *Store) settleInboxClaimFacts(f *flightMemory, a *inboxClaimAttempt) {
	defer claimSettleWG.Done()
	defer func() {
		f.mu.Lock()
		mergeAbort := false
		for _, id := range a.items {
			if row := f.inbox[id]; row != nil && row.mergeWakeAbort == a {
				row.mergeWakeAbort = nil
				mergeAbort = true
			}
		}
		f.mu.Unlock()
		if mergeAbort {
			// The DAG scanner must revisit after the abort writer releases
			// the old claim evidence; the earlier inbox event can race it.
			signalWork(WorkChangeInbox)
		}
	}()
	started := time.Now()
	for attempt := 0; ; attempt++ {
		err := s.settleInboxClaimFactsOnce(f, a)
		if err == nil {
			s.log.Info("conversation.inbox.claim_record_settled", "module", "conversation", "conversation_id", a.conversation, "claim_id", a.id,
				"operation_id", a.operation, "abort_recorded", a.abortOwed, "attempts", attempt+1, "elapsed_ms", time.Since(started).Milliseconds())
			return
		}
		if attempt >= len(claimSettleBackoff) {
			f.mu.Lock()
			a.settling = false
			f.mu.Unlock()
			s.log.Warn("conversation.inbox.claim_record_unsettled", "module", "conversation", "conversation_id", a.conversation, "claim_id", a.id,
				"operation_id", a.operation, "attempts", attempt+1, "cause", err.Error(),
				"effect", "the claim is decided in memory; its transcript record is incomplete and is not retried again")
			return
		}
		s.log.Warn("conversation.inbox.claim_record_retry", "module", "conversation", "conversation_id", a.conversation, "claim_id", a.id,
			"attempt", attempt+1, "retry_in_ms", claimSettleBackoff[attempt].Milliseconds(), "cause", err.Error())
		time.Sleep(claimSettleBackoff[attempt])
	}
}

// settleInboxClaimFactsOnce runs one pass under f.mu (released around each
// write). On success it clears settling in the same hold, so a release that
// lands during the pass is seen by the pass loop or starts a new writer.
func (s *Store) settleInboxClaimFactsOnce(f *flightMemory, a *inboxClaimAttempt) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("claim record write panicked: %v", r)
		}
	}()
	for pass := 0; pass < 3; pass++ {
		if err = s.settleInboxClaimFactsLocked(context.Background(), f, a); err != nil {
			return err
		}
		if !inboxClaimOwesFacts(a) {
			a.settling = false
			return nil
		}
	}
	return errors.New("claim record kept changing while it was written")
}

func (s *Store) settleInboxClaimFactsLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	for i := range a.steps {
		step := &a.steps[i]
		if !step.claimed && !a.abortOwed {
			step.attempted = true
			err = s.writeClaimStep(ctx, f, a, files, step, step.claim)
			step.claimed, step.attempted = err == nil, err == nil
			if err != nil {
				return err
			}
		}
		if !a.abortOwed || step.aborted || !step.attempted {
			continue // nothing to undo, or its claim write never began or failed
		}
		if err = s.writeClaimStep(ctx, f, a, files, step, step.abort); err != nil {
			return err
		}
		step.aborted = true
	}
	return nil
}

func (s *Store) writeClaimStep(ctx context.Context, f *flightMemory, a *inboxClaimAttempt, files *TranscriptFiles, step *inboxClaimStep, value any) error {
	err := inboxClaimIO(ctx, f, a, func() error { return files.AppendFact(ctx, string(a.conversation), step.name, value) })
	if err != nil {
		return fmt.Errorf("claim %s record write: %w", a.id, err)
	}
	return nil
}
