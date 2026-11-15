package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func SetupJobArchivePrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	body, err := decodeSetupJob(job)
	if err != nil {
		return "", err
	}
	return body.PrincipalID, nil
}

// ReserveJobLifecycleNotification reserves the retained job's exact command
// scope before Jobs enters a placement or deletion mutation. The returned
// mark and release are invoked by the lifecycle owner after its locks leave.
func (m *Manager) ReserveJobLifecycleNotification(job jobfiles.Job) (mark func(), release func(), err error) {
	body, err := decodeSetupJob(job)
	if err != nil {
		return nil, nil, err
	}
	scope, err := m.ensureStateDelivery().TryReserve(body.CommandID)
	if err != nil {
		return nil, nil, stateDeliveryAdmissionError()
	}
	mark = func() {
		m.bumpSetupProjection()
		if !scope.Mark() {
			panic("onboarding: lifecycle state scope is not owned")
		}
	}
	return mark, scope.Release, nil
}

func (m *Manager) VerifySetupJobDeletion(ctx context.Context, job jobfiles.Job) error {
	if ctx == nil {
		return errors.New("setup job deletion requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := decodeSetupJob(job)
	if err != nil {
		return err
	}
	interrupted := job.State == jobfiles.StateInterrupted || body.Operation.Status == seam.LocalModelQueued || body.Operation.Status == seam.LocalModelRunning
	unknownEffect := body.EffectState == "intent" || body.EffectState == "unconfirmed" || (interrupted && body.EffectPhase != "")
	if len(body.Resources) == 0 && (body.EffectPhase == "install" || body.EffectPhase == "start") && unknownEffect {
		return errors.New("legacy setup cleanup evidence is unavailable")
	}
	for _, resource := range body.Resources {
		if resource.State != "released" && resource.State != "not_created" {
			return errors.New("setup resource cleanup remains unconfirmed")
		}
	}
	if body.CleanupUnconfirmed || body.CleanupAtRisk || (unknownEffect && !body.EffectAcknowledged) {
		return errors.New("setup outcome or cleanup remains unconfirmed")
	}
	return nil
}

func (m *Manager) JobDropped(id string, deleted bool) error {
	m.mu.Lock()
	op := m.ops[id]
	if op == nil || op.kind != "embedding_setup" || op.setupJobID != id {
		op = nil
	}
	m.mu.Unlock()
	var scope *stateScopeLease
	if op != nil {
		var err error
		scope, err = m.ensureStateDelivery().TryReserve(op.id)
		if err != nil {
			return stateDeliveryAdmissionError()
		}
		defer scope.Release()
	}
	notify, err := m.JobDroppedDeferred(id, deleted)
	if notify != nil {
		notify()
	}
	if err == nil && scope != nil {
		m.bumpSetupProjection()
		if !scope.Mark() {
			panic("onboarding: direct lifecycle state scope is not owned")
		}
	}
	return err
}

// JobDroppedDeferred observes a previously handed-off lease before reconciling
// placement. Jobs invokes the returned notification outside lifecycle locks.
func (m *Manager) JobDroppedDeferred(id string, deleted bool) (func(), error) {
	m.mu.Lock()
	op := m.ops[id]
	if op == nil || op.kind != "embedding_setup" || op.setupJobID != id {
		op = nil
	}
	m.mu.Unlock()
	if op != nil {
		m.releaseSetupLease(op, false)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, op := range m.ops {
		if op.kind == "embedding_setup" && op.setupJobID == id {
			if op.setupLease != nil {
				return nil, errors.New("setup cleanup or owner work is still active")
			}
			delete(m.ops, key)
			return nil, nil
		}
	}
	return nil, nil
}

func (m *Manager) JobRestored(job jobfiles.Job) error {
	mark, release, err := m.ReserveJobLifecycleNotification(job)
	if err != nil {
		return err
	}
	defer release()
	if _, err = m.JobRestoredDeferred(job); err != nil {
		return err
	}
	mark()
	return nil
}

// JobRestoredDeferred validates the owner projection. The lifecycle owner's
// already-reserved token publishes the notification after its locks release.
func (m *Manager) JobRestoredDeferred(job jobfiles.Job) (func(), error) {
	_, err := decodeSetupJob(job)
	return nil, err
}
