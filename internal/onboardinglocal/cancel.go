package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (m *Manager) Cancel(ctx context.Context, operationID string) (seam.LocalModelSnapshot, error) {
	return m.cancelOperation(ctx, operationID, "")
}

func (m *Manager) cancelOperation(ctx context.Context, operationID string, principal seam.OpaqueID) (seam.LocalModelSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	if invalidToken(operationID, 128) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Cancel requires an operation id."}
	}
	key := operationID
	if principal != "" {
		key = setupJobID(principal, operationID)
	}
	var op *operation
	var bindingID string
	var setup, active bool
	var setupStateUser, pullCancelUser bool
	var fencedTerminal bool
	var pendingCancel bool
	var fencedView seam.LocalModelOperation
	var process seam.JobProcess
	var reject error
	func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		op = m.ops[key]
		if op == nil || (op.kind == "embedding_setup" && (principal == "" || op.principalID != principal || op.setupJobID != key || op.id != operationID)) || (op.kind != "embedding_setup" && principal != "") {
			reject = &Error{Cause: "operation_not_found", Message: "The local model operation is unavailable."}
			return
		}
		bindingID = op.bindingID
		setup = op.kind == "embedding_setup"
		if setup && op.setupCancelPending != 0 {
			op.stateUsers++
			setupStateUser = true
			pendingCancel = true
			return
		}
		if setup && op.setupAggregateFence != nil {
			if op.view.Status == seam.LocalModelInterrupted {
				op.stateUsers++
				setupStateUser = true
				op.setupCancelPending = 1
				m.bumpSetupProjection()
				pendingCancel = true
				return
			}
			fencedTerminal, fencedView = true, op.view
			return
		}
		active = op.view.Status != "succeeded" && op.view.Status != "failed" && op.view.Status != "cancelled"
		if active {
			if setup {
				if op.setupLease == nil || op.setupLease.releasing || op.setupLease.handedOff {
					reject = &Error{Cause: "setup_busy", Message: "The setup owner is settling; check the original operation."}
					return
				}
				op.stateUsers++
				setupStateUser = true
			} else {
				if op.pullScopeReleased {
					reject = &Error{Cause: "state_delivery_busy", Message: "The pull owner is settling; check the original operation."}
					return
				}
				op.pullCancelRefs++
				pullCancelUser = true
			}
			process = op.process
			op.cancelRequested = true
			if op.view.Cause != "process_cleanup_unconfirmed" {
				op.view.Cause = "cancel_requested"
			}
			op.view.ObservedAt = now()
			for launch := range m.launches {
				if launch.op == op {
					m.markLaunchUnconfirmedLocked(launch)
				}
			}
		} else {
			for candidate := range m.pendingProcesses {
				if m.processOperations[candidate] == op {
					process = candidate
					break
				}
			}
		}
	}()
	if reject != nil {
		return seam.LocalModelSnapshot{}, reject
	}
	if setupStateUser {
		defer m.finishSetupStateUser(op)
	}
	if pullCancelUser {
		defer m.finishPullCancel(op)
	}
	if pendingCancel {
		op.cancel()
		m.changedOperation(op)
		return seam.LocalModelSnapshot{}, &Error{Cause: "persistence_unconfirmed", Message: "Cancellation is pending and has not been saved yet. Refresh the setup job; retry its saved status if needed."}
	}
	if fencedTerminal {
		return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: fencedView.ConfigRevision, Endpoint: fencedView.Endpoint, Models: []seam.LocalModel{}, Operation: &fencedView}, nil
	}
	if setup && active {
		if err := m.persistSetup(op); err != nil {
			m.changedOperation(op)
			return seam.LocalModelSnapshot{}, err
		}
		op.cancel()
	} else if active {
		op.cancel()
	}
	if active {
		m.changedOperation(op)
	}
	if process != nil {
		_, cleanupErr, settled := m.settleProcessContext(ctx, op, process, true)
		if !settled && cleanupErr != nil {
			return seam.LocalModelSnapshot{}, errors.Join(cleanupErr, ctx.Err())
		}
	}
	m.mu.Lock()
	launchPending := m.hasLaunchForLocked(op)
	m.mu.Unlock()
	if launchPending {
		return seam.LocalModelSnapshot{}, &Error{Cause: "process_cleanup_unconfirmed", Message: "The process launch outcome is still unconfirmed."}
	}
	if !m.retryRetainedPathsFor(ctx, op) {
		return seam.LocalModelSnapshot{}, errors.Join(&Error{Cause: "staging_cleanup_unconfirmed", Message: "The setup cleanup is still unconfirmed."}, ctx.Err())
	}
	m.log.Info("onboarding local model operation cancellation requested", "operation_id", operationID, "receipt", true)
	if setup {
		// Cancellation intent was persisted and the checks above have not
		// reported a cleanup failure. Capture the actual operation rather than
		// racing a live worker through a separate inventory read.
		m.mu.Lock()
		if m.ops[key] != op || op.principalID != principal {
			m.mu.Unlock()
			return seam.LocalModelSnapshot{}, &Error{Cause: "operation_not_found", Message: "The setup operation changed; check its retained status."}
		}
		view := op.view
		m.mu.Unlock()
		if active {
			m.changedOperation(op)
		}
		return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, ConfigRevision: view.ConfigRevision,
			Endpoint: view.Endpoint, Models: []seam.LocalModel{}, Operation: &view}, nil
	}
	targetRevision, targetEndpoint, _, targetErr := m.target(ctx, bindingID)
	if targetErr != nil {
		return m.targetUnavailable(operationID), nil
	}
	return m.readInventory(ctx, operationID, localTarget{bindingID: bindingID, revision: targetRevision, endpoint: targetEndpoint})
}
