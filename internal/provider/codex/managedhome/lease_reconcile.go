package managedhome

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Every caller holds the exclusive OS home lock before touching the marker.
func reconcileLease(ctx context.Context, h *Home, marker leaseMarker) error {
	if marker.LayoutVersion == 2 {
		return reconcileV2(ctx, h, marker)
	}
	if err := contextErr(ctx); err != nil {
		return err
	}
	if marker.PID > 0 {
		gone, err := processGone(marker.PID)
		if err != nil || !gone {
			h.manager.logV2("reconcile_retry", h, marker, "unknown", "legacy_process_not_gone")
			return resourceRetry("legacy_process_not_gone", err)
		}
	}
	// Layout1 has no incarnation token: observe its PID, never kill through it.
	return removeReconciledMarker(h, marker, "legacy_process_gone")
}

func reconcileV2(ctx context.Context, h *Home, marker leaseMarker) error {
	if err := contextErr(ctx); err != nil {
		return err
	}
	owner, err := hostprocess.Current(ctx)
	if err != nil || !validHostIdentity(owner) {
		return resourceRetry("owner_identity_unavailable", err)
	}
	if owner.MachineID != marker.Host.MachineID {
		h.manager.logV2("reconcile_retry", h, marker, "unknown", "owner_machine_unknown")
		return resourceRetry("owner_machine_unknown", nil)
	}
	sessionID, sessionErr := currentSessionID(ctx)
	if sessionErr != nil || sessionID != marker.SessionID {
		// A changed Windows session is not owner-liveness evidence. Read the
		// exact owner incarnation even after reboot/session drift.
		h.manager.logV2("reconcile_session_observed", h, marker, "unknown", "owner_session_changed")
	}
	observation := hostprocess.Observe(ctx, marker.Host)
	h.manager.logV2Observed("reconcile_owner_observed", h, marker, "unknown", "owner_observed", observation, seam.HostProcessObservation{})
	if marker.Host != owner && observation.State != "dead" {
		h.manager.logV2Observed("reconcile_retry", h, marker, "unknown", "owner_not_dead", observation, seam.HostProcessObservation{})
		return resourceRetry("owner_not_dead", sessionErr)
	}
	// The same-process owner reached this point only after its OS lock was
	// released. Its abandoned cleanup can be retried in this running session.
	state, err := cleanupLeaseResource(ctx, h, marker)
	if err != nil {
		return err
	}
	return removeReconciledMarker(h, marker, string(state))
}

func cleanupLeaseResource(ctx context.Context, h *Home, marker leaseMarker) (jobState, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	state, err := probeLeaseJob(marker)
	if err != nil || state == jobUnknown {
		logCleanupCause(h, marker, state, "job_probe_unknown", err, 0)
		return state, resourceRetry("job_probe_unknown", err)
	}
	if state == jobActive {
		started := time.Now()
		cleanupErr := terminateOrphanJob(ctx, marker)
		state, err = probeLeaseJob(marker)
		if err != nil || (state != jobAbsent && state != jobEmpty) {
			cause := errors.Join(cleanupErr, err)
			logCleanupCause(h, marker, state, "reconcile_orphan_survived", cause, time.Since(started))
			return state, resourceRetry("orphan_cleanup_pending", cause)
		}
		logCleanupCause(h, marker, state, "reconcile_orphan_terminated", nil, time.Since(started))
	}
	if marker.PID > 0 {
		child := seam.HostProcessIdentity{MachineID: marker.Host.MachineID, PID: uint32(marker.PID), CreationToken: marker.CreationToken}
		lastState, lastReason := "", ""
		for {
			observation := hostprocess.Observe(ctx, child)
			if observation.State != lastState || observation.Reason != lastReason {
				h.manager.logV2Observed("reconcile_child_observed", h, marker, string(state), "child_observed", seam.HostProcessObservation{}, observation)
				lastState, lastReason = observation.State, observation.Reason
			}
			if observation.State == "dead" {
				break
			}
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
				return state, resourceRetry("child_cleanup_"+observation.Reason, ctx.Err())
			}
		}
	}
	return state, nil
}

func removeReconciledMarker(h *Home, marker leaseMarker, state string) error {
	current, present, err := readMarker(h.path, h.storageID())
	if err != nil || !present || current != marker {
		return resourceCause("lease_marker_conflict", err)
	}
	if err := os.Remove(filepath.Join(h.path, markerName)); err != nil {
		return resourceCause("lease_marker_remove_failed", err)
	}
	h.manager.logV2("reconciled", h, marker, state, "none")
	return nil
}

func logCleanupCause(h *Home, marker leaseMarker, state jobState, event string, err error, elapsed time.Duration) {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	h.manager.log.Info("managed native lease cleanup", "receipt", true, "event", event,
		"home_id", h.storageID(), "lease_nonce", marker.Nonce, "owner_contract", marker.OwnerContract,
		"pgid", leasePGID(marker), "child_pid", marker.PID, "job_state", string(state),
		"elapsed_ms", elapsed.Milliseconds(), "cause_type", event, "errno", int(errno),
		"cancelled", errors.Is(err, context.Canceled), "deadline_exceeded", errors.Is(err, context.DeadlineExceeded))
}
