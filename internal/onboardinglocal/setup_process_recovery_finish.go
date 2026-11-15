package onboardinglocal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type setupRecoveryOutcome struct {
	attempt     *setupPinnedAttempt
	original    jobfiles.Job
	observed    jobfiles.Job
	unconfirmed jobfiles.Job
}

// Both outcome envelopes and the observation pin exist before the process
// call. A later save failure can therefore retain the actual observed result.
func (m *Manager) prepareSetupProcessRecoveryOutcome(ctx context.Context, store *jobfiles.Store, jobID string, principal seam.OpaqueID, resourceID, commandID string) (*setupRecoveryOutcome, error) {
	attempt, err := m.beginSetupAuxPin(ctx, store, jobID, nil)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			m.finishSetupAuxPin(attempt)
		}
	}()
	m.setupMu.Lock()
	setupLocked := true
	defer func() {
		if setupLocked {
			m.setupMu.Unlock()
		}
	}()
	job, archived, err := store.ReadRetained(jobID)
	var body setupJobBody
	if err == nil && !archived {
		body, err = decodeSetupJob(job)
	} else if err == nil {
		err = errors.New("setup job was archived during recovery")
	}
	if err == nil && body.PrincipalID != principal {
		err = errors.New("setup job owner changed")
	}
	index := -1
	if err == nil {
		for i := range body.Resources {
			resource := &body.Resources[i]
			if resource.ID == resourceID && resource.RecoveryCommand == commandID && resource.RecoveryState == "intent" {
				index = i
				break
			}
		}
		if index < 0 {
			err = errors.New("setup recovery intent changed")
		}
	}
	var yes, no jobfiles.Job
	if err == nil {
		body.Resources[index].RecoveryState = "unconfirmed"
		var raw []byte
		raw, err = json.Marshal(body)
		if err == nil {
			no = job
			no.Body = raw
			no = jobfiles.PrepareActiveReplacement(no)
		}
	}
	if err == nil {
		body.Resources[index].RecoveryState = "observed"
		body.Resources[index].State = "released"
		var raw []byte
		raw, err = json.Marshal(body)
		if err == nil {
			yes = job
			yes.Body = raw
			yes = jobfiles.PrepareActiveReplacement(yes)
		}
	}
	m.setupMu.Unlock()
	setupLocked = false
	if err != nil {
		return nil, err
	}
	if err = attempt.setPrepared(no); err != nil {
		return nil, err
	}
	keep = true
	return &setupRecoveryOutcome{attempt: attempt, original: job, observed: yes, unconfirmed: no}, nil
}

// A true retained result transfers the owner lease to the pending attempt.
// This method never repeats the process call.
func (m *Manager) finishSetupProcessRecovery(outcome *setupRecoveryOutcome, cold *setupColdAttempt, observed bool) (bool, error) {
	if observed {
		m.mu.Lock()
		if m.setupColdAttempts[cold.original.ID] != cold {
			m.mu.Unlock()
			return true, errors.New("setup recovery owner changed")
		}
		// This one transition is epoch fenced: readers copy under m.mu and
		// reject a snapshot if the selected exact outcome changed.
		outcome.attempt.prepared = outcome.observed
		m.bumpSetupProjection()
		m.mu.Unlock()
	}
	// A panic after entering the writer must not cause a retry to submit the
	// outcome again or repeat the already admitted process operation.
	m.mu.Lock()
	cold.attempted = true
	m.mu.Unlock()
	matched, attempted, err := outcome.attempt.write(context.Background(), outcome.original)
	notifyErr := outcome.attempt.notifyOnce()
	m.mu.Lock()
	cold.attempted = attempted
	m.mu.Unlock()
	if err != nil || notifyErr != nil || !matched {
		if err == nil {
			err = notifyErr
		}
		return true, setupColdAttemptError(err)
	}
	if err = m.finalizeSetupColdAttempt(context.Background(), cold); err != nil {
		return true, setupColdAttemptError(err)
	}
	return false, nil
}
