package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A reservation remains owned until Start returns a handle or confirms no child.
type ownedLaunch struct {
	op          *operation
	done        chan struct{}
	unknown     bool
	task        *ownedCleanupAttempt
	process     seam.JobProcess
	cleanupGate bool
	cleanupPath string
}

func (m *Manager) reserveLaunch(ctx context.Context, op *operation, cleanupPath string) (*ownedLaunch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if op != nil && op.setupAggregateFence != nil {
		return nil, &Error{Cause: "setup_busy", Message: "Setup cleanup is being confirmed."}
	}
	cleanup := cleanupPath != "" && op != nil && m.retainedPaths[cleanupPath] == op && m.pathCleanup[cleanupPath] != nil
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if (m.closed || (op != nil && op.cancelRequested)) && !cleanup {
		return nil, &Error{Cause: "host_shutting_down", Message: "The local model host is stopping."}
	}
	if cleanupPath != "" && !cleanup {
		return nil, &Error{Cause: "staging_cleanup_unconfirmed", Message: "The cleanup owner could not be confirmed."}
	}
	for launch := range m.launches {
		if launch.cleanupGate && launch.op == op && cleanupPath != launch.cleanupPath {
			return nil, &Error{Cause: "staging_cleanup_unconfirmed", Message: "Setup cleanup is in progress."}
		}
		if launch.unknown && launch.op == op {
			return nil, &Error{Cause: "process_cleanup_unconfirmed", Message: "A previous process launch outcome is unconfirmed."}
		}
	}
	if m.launches == nil {
		m.launches = make(map[*ownedLaunch]struct{})
	}
	reservation := &ownedLaunch{op: op, done: make(chan struct{})}
	m.launches[reservation] = struct{}{}
	if op != nil {
		op.launchProducers++
	}
	m.bumpSetupProjection()
	return reservation, nil
}

func (m *Manager) launchOwned(ctx context.Context, op *operation, cleanupPath string, spec seam.JobProcessSpec, sink seam.JobOutputSink) (seam.JobProcess, error, bool) {
	reservation, err := m.reserveLaunch(ctx, op, cleanupPath)
	if err != nil {
		return nil, err, false
	}
	defer func() {
		if op != nil {
			m.mu.Lock()
			op.launchProducers--
			m.mu.Unlock()
			m.maybeReleaseSetupLease(op)
		}
	}()
	resourceID, err := m.reserveSetupResource(op, "process", "", "", "")
	if err != nil {
		m.mu.Lock()
		delete(m.launches, reservation)
		close(reservation.done)
		m.bumpSetupProjection()
		m.mu.Unlock()
		return nil, err, false
	}
	m.mu.Lock()
	cleanup := cleanupPath != "" && op != nil && m.retainedPaths[cleanupPath] == op && m.pathCleanup[cleanupPath] != nil
	stopped := ctx.Err() != nil || ((m.closed || (op != nil && op.cancelRequested)) && !cleanup)
	m.mu.Unlock()
	if stopped {
		persistErr := m.settleSetupResource(op, resourceID, "not_created")
		m.mu.Lock()
		delete(m.launches, reservation)
		close(reservation.done)
		m.bumpSetupProjection()
		m.mu.Unlock()
		return nil, errors.Join(&Error{Cause: "host_shutting_down", Message: "The local model host is stopping."}, ctx.Err(), persistErr), false
	}
	process, err := func() (process seam.JobProcess, err error) {
		defer func() {
			if value := recover(); value != nil {
				m.retainUnknownPanickedLaunch(reservation)
				panic(value)
			}
		}()
		return m.launcher().Start(ctx, spec, sink)
	}()
	m.mu.Lock()
	if process == nil && err == nil {
		reservation.unknown = true
		m.bumpSetupProjection()
		changed := m.markLaunchUnconfirmedLocked(reservation)
		if changed {
			m.changedOperation(op)
		}
		m.mu.Unlock()
		_ = m.settleSetupResource(op, resourceID, "unconfirmed")
		return nil, &Error{Cause: "process_cleanup_unconfirmed", Message: "The process launch outcome could not be confirmed."}, true
	}
	if process != nil {
		// The reservation owns the returned handle while its evidence is
		// persisted; Close can wait without racing cleanup against that write.
		reservation.process = process
	}
	m.mu.Unlock()
	var evidenceErr error
	func() {
		defer func() {
			if value := recover(); value != nil {
				m.retainPanickedLaunchHandle(reservation, resourceID)
				panic(value)
			}
		}()
		if process == nil {
			evidenceErr = m.settleSetupResource(op, resourceID, "not_created")
		} else if resourceID != "" {
			identity := process.Identity()
			if identity.MachineID == "" || len(identity.MachineID) > 512 || identity.PID == 0 || identity.CreationToken == "" || len(identity.CreationToken) > 512 {
				evidenceErr = errors.Join(errors.New("process incarnation is unconfirmed"), m.settleSetupResource(op, resourceID, "unconfirmed"))
			} else {
				evidence := setupResourceIdentity{Process: &identity}
				if native, ok := process.(seam.JobNativeGroupRecovery); ok && native.NativeProcessGroupRecoveryIdentity() == identity {
					evidence.Provenance = "native_process_group"
				}
				evidenceErr = m.observeSetupResource(op, resourceID, evidence)
			}
		}
	}()
	m.mu.Lock()
	if process != nil {
		m.ownedProcesses[process] = struct{}{}
		m.processOperations[process] = op
		if op != nil {
			op.process = process
			if resourceID != "" {
				if op.processResources == nil {
					op.processResources = make(map[seam.JobProcess]string)
				}
				op.processResources[process] = resourceID
			}
		}
	}
	closed := m.closed || (op != nil && op.cancelRequested)
	late := process != nil && (evidenceErr != nil || (cleanupPath == "" && (closed || ctx.Err() != nil)))
	if late {
		reservation.task, _ = m.beginProcessCleanupLocked(op, process, true)
	}
	delete(m.launches, reservation)
	close(reservation.done)
	m.bumpSetupProjection()
	restored := process == nil && m.restoreLaunchCauseLocked(op)
	if restored {
		m.changedOperation(op)
	}
	m.mu.Unlock()
	if process == nil {
		_ = m.persistSetup(op)
		m.maybeReleaseSetupLease(op)
	}
	if late {
		wait, cancel := context.WithTimeout(context.Background(), ownedCleanupWait)
		_, cleanupErr, settled := m.waitProcessCleanup(wait, reservation.task, op)
		cancel()
		if !settled {
			return nil, errors.Join(&Error{Cause: "process_cleanup_unconfirmed", Message: "The process launch was interrupted and cleanup is unconfirmed."}, cleanupErr), true
		}
		return nil, errors.Join(&Error{Cause: "host_shutting_down", Message: "The local model host is stopping or process evidence is unconfirmed."}, err, ctx.Err(), evidenceErr), true
	}
	return process, errors.Join(err, evidenceErr), process != nil
}
