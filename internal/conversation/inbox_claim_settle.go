package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// claimSettleBackoff spaces the background writer's retries. A package value so
// a test can shorten it; claimSettleWG lets a test wait for the writer.
var (
	claimSettleBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	claimSettleWG      sync.WaitGroup
)

// inboxClaimOwesFacts reports what the transcript record of a claim still
// lacks: a claim fact never written, a write whose outcome is unknown, or the
// abort fact of a claim that was undone.
func inboxClaimOwesFacts(a *inboxClaimAttempt) bool {
	if a.ioPanic {
		return true
	}
	for _, step := range a.steps {
		if step.claimErr != nil || step.abortErr != nil || (!step.claimed && !a.abortOwed) || (a.abortOwed && step.claimed && !step.aborted) {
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
	if a.ioPanic {
		// A write panicked: whether its line landed is read from the transcript.
		if err = s.claimStepsFromTranscript(ctx, f, a); err != nil {
			return fmt.Errorf("claim %s read back: %w", a.id, err)
		}
	}
	for i := range a.steps {
		step := &a.steps[i]
		if step.claimErr != nil {
			var found bool
			e := inboxClaimIO(ctx, f, a, func() error {
				var err error
				found, err = reconcileTranscriptFact(ctx, string(a.conversation), step.name, step.claim, step.claimErr, files)
				return err
			})
			if e != nil {
				return fmt.Errorf("claim %s record read back: %w", a.id, e)
			}
			step.claimed, step.claimErr = found, nil
			if found {
				notifyActivityContext(ctx, string(a.conversation))
			}
		}
		if !step.claimed {
			if a.abortOwed {
				continue // never reached the transcript: nothing to undo
			}
			if err = s.writeClaimStep(ctx, f, a, files, step, step.claim, &step.claimErr); err != nil {
				return err
			}
			step.claimed = true
		}
		if !a.abortOwed || step.aborted {
			continue
		}
		if step.abortErr != nil {
			var found bool
			e := inboxClaimIO(ctx, f, a, func() error {
				var err error
				found, err = reconcileTranscriptFact(ctx, string(a.conversation), step.name, step.abort, step.abortErr, files)
				return err
			})
			if e != nil {
				return fmt.Errorf("claim %s abort record read back: %w", a.id, e)
			}
			step.abortErr, step.aborted = nil, found
			if found {
				notifyActivityContext(ctx, string(a.conversation))
				continue
			}
		}
		if err = s.writeClaimStep(ctx, f, a, files, step, step.abort, &step.abortErr); err != nil {
			return err
		}
		step.aborted = true
	}
	return nil
}

func (s *Store) writeClaimStep(ctx context.Context, f *flightMemory, a *inboxClaimAttempt, files *TranscriptFiles, step *inboxClaimStep, value any, unknown *error) error {
	err := inboxClaimIO(ctx, f, a, func() error { return files.AppendFact(ctx, string(a.conversation), step.name, value) })
	if err != nil {
		var attempted *TranscriptAppendError
		if errors.As(err, &attempted) {
			*unknown = err
		}
		return fmt.Errorf("claim %s record write: %w", a.id, err)
	}
	return nil
}

// claimStepsFromTranscript settles a claim whose write panicked: the claim and
// abort facts carrying this claim's id are looked up in the transcript.
func (s *Store) claimStepsFromTranscript(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) error {
	type seen struct{ claimed, aborted bool }
	found := make([]seen, len(a.steps))
	err := inboxClaimIO(ctx, f, a, func() error {
		for i, step := range a.steps {
			rows, err := s.strictInboxClaimHistory(ctx, a.conversation, step.name)
			if err != nil {
				return err
			}
			for _, raw := range rows {
				var fact struct {
					Phase   string        `json:"phase"`
					ClaimID seam.OpaqueID `json:"claim_id"`
					ItemID  seam.OpaqueID `json:"item_id"`
				}
				if json.Unmarshal(raw, &fact) != nil || fact.ClaimID != a.id || (step.name != factInboxClaim && fact.ItemID != claimStepItem(step.claim)) {
					continue
				}
				if fact.Phase == "claim_aborted" {
					found[i].aborted = true
				} else {
					found[i].claimed = true
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := range a.steps {
		a.steps[i].claimed, a.steps[i].aborted = found[i].claimed, found[i].aborted
		a.steps[i].claimErr, a.steps[i].abortErr = nil, nil
	}
	a.ioPanic = false
	return nil
}

func claimStepItem(claim any) seam.OpaqueID {
	switch v := claim.(type) {
	case goalWakeFact:
		return v.ItemID
	case jobWakeFact:
		return v.ItemID
	}
	return ""
}
