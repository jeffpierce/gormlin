package managedhome

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func deriveJobName(homeID, nonce string) string {
	return "Local\\gormlin-codex-" + homeID + "-" + nonce
}

func validMarker(marker leaseMarker, expectedHomeID string) bool {
	if !validPurpose(Purpose(marker.Purpose)) || !validNonce(marker.Nonce) || marker.PID < 0 || uint64(marker.PID) > uint64(^uint32(0)) {
		return false
	}
	if marker.LayoutVersion == 1 {
		return marker.OwnerContract == "" && marker.JobName == "" && marker.CreationToken == "" && marker.Host == (seam.HostProcessIdentity{}) && marker.SessionID == 0
	}
	if marker.LayoutVersion != 2 || marker.OwnerContract != v2OwnerContract || expectedHomeID == "" || !validHostIdentity(marker.Host) || marker.JobName != deriveJobName(expectedHomeID, marker.Nonce) {
		return false
	}
	if marker.PID == 0 {
		return marker.CreationToken == ""
	}
	return validCreationToken(marker.CreationToken)
}

func validNonce(nonce string) bool {
	if len(nonce) != 32 || strings.ToLower(nonce) != nonce {
		return false
	}
	_, err := hex.DecodeString(nonce)
	return err == nil
}

func validHostIdentity(id seam.HostProcessIdentity) bool {
	if len(id.MachineID) != 64 || id.PID == 0 || !validCreationToken(id.CreationToken) {
		return false
	}
	_, err := hex.DecodeString(id.MachineID)
	return err == nil
}

func (h *Home) AcquireAtomicJob(ctx context.Context, purpose Purpose) (*Lease, error) {
	if h == nil || h.manager == nil {
		return nil, resourceFailure("home_missing")
	}
	if err := contextErr(ctx); err != nil {
		return nil, err
	}
	if !validPurpose(purpose) {
		return nil, resourceFailure("lease_purpose_invalid")
	}
	if err := managedRoot(h.manager.root, false); err != nil {
		return nil, err
	}
	preparationLock, err := h.manager.lockPreparation(ctx, h.affinity)
	if err != nil {
		return nil, err
	}
	defer preparationLock.Close()
	if err := secureDirectory(h.path, false); err != nil {
		return nil, err
	}
	if err := h.checkManifest(false); err != nil {
		return nil, err
	}
	lock, err := openExclusive(filepath.Join(h.path, lockName))
	if err != nil {
		h.manager.logLockFailure(h, err)
		return nil, resourceRetry("home_lock_unavailable", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = lock.Close()
		}
	}()
	if err := h.checkManifest(false); err != nil {
		return nil, err
	}
	if marker, present, err := readMarker(h.path, h.storageID()); err != nil {
		return nil, err
	} else if present {
		if err := reconcileLease(ctx, h, marker); err != nil {
			return nil, err
		}
	}
	owner, err := hostprocess.Current(ctx)
	if err != nil || !validHostIdentity(owner) {
		return nil, resourceFailure("owner_identity_unavailable")
	}
	sessionID, err := currentSessionID(ctx)
	if err != nil {
		return nil, resourceFailure("owner_session_unavailable")
	}
	nonce, err := newNonce()
	if err != nil {
		return nil, resourceFailure("lease_nonce_failed")
	}
	jobName := deriveJobName(h.storageID(), nonce)
	marker := leaseMarker{LayoutVersion: 2, OwnerContract: v2OwnerContract, Nonce: nonce, Purpose: string(purpose), Host: owner, SessionID: sessionID, JobName: jobName}
	if err := atomicWrite(filepath.Join(h.path, markerName), markerBytes(marker), false); err != nil {
		return nil, resourceFailure("lease_marker_write_failed")
	}
	keep = true
	h.manager.logV2("acquired", h, marker, "none", "none")
	return &Lease{home: h, lock: lock, nonce: nonce, purpose: purpose, layout: 2, jobName: jobName, host: owner, sessionID: sessionID, creationToken: ""}, nil
}

func (l *Lease) JobName() string {
	if l == nil || l.layout != 2 {
		return ""
	}
	return l.jobName
}

func (l *Lease) ObserveProcessIdentity(pid int, creationToken string) error {
	if l == nil || l.layout != 2 {
		return resourceFailure("atomic_lease_required")
	}
	if pid <= 0 || uint64(pid) > uint64(^uint32(0)) || !validCreationToken(creationToken) {
		return resourceFailure("process_identity_invalid")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return resourceFailure("lease_closed")
	}
	marker, present, err := readMarker(l.home.path, l.home.storageID())
	if err != nil || !present || !l.markerMatches(marker) {
		return resourceFailure("lease_marker_conflict")
	}
	if marker.PID != 0 && (marker.PID != pid || marker.CreationToken != creationToken) {
		return resourceFailure("process_identity_conflict")
	}
	marker.PID, marker.CreationToken = pid, creationToken
	if err := atomicWrite(filepath.Join(l.home.path, markerName), markerBytes(marker), true); err != nil {
		return resourceFailure("lease_marker_update_failed")
	}
	l.pid, l.creationToken = pid, creationToken
	l.home.manager.logV2("process_observed", l.home, marker, "none", "none")
	return nil
}

func (l *Lease) markerMatches(marker leaseMarker) bool {
	return marker.LayoutVersion == 2 && marker.Nonce == l.nonce && marker.Purpose == string(l.purpose) && marker.JobName == l.jobName && marker.Host == l.host && marker.SessionID == l.sessionID && marker.PID == l.pid && marker.CreationToken == l.creationToken
}

func (l *Lease) releaseV2() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		if l.abandoned {
			return resourceFailure("lease_abandoned")
		}
		return nil
	}
	marker, present, err := readMarker(l.home.path, l.home.storageID())
	if err != nil || !present || !l.markerMatches(marker) {
		return resourceFailure("lease_marker_conflict")
	}
	state, err := cleanupLeaseResource(context.Background(), l.home, marker)
	if err != nil || (state != jobAbsent && state != jobEmpty) {
		l.home.manager.logV2("release_retry", l.home, marker, string(state), "job_not_empty_or_unobserved")
		return resourceRetry("job_cleanup_pending", err)
	}
	if marker.PID > 0 {
		child := seam.HostProcessIdentity{MachineID: marker.Host.MachineID, PID: uint32(marker.PID), CreationToken: marker.CreationToken}
		observation := hostprocess.Observe(context.Background(), child)
		l.home.manager.logV2Observed("release_child_observed", l.home, marker, string(state), "child_observed", seam.HostProcessObservation{}, observation)
		if observation.State != "dead" {
			l.home.manager.logV2Observed("release_retry", l.home, marker, string(state), "child_not_dead", seam.HostProcessObservation{}, observation)
			return resourceRetry("child_cleanup_pending", nil)
		}
	}
	current, present, err := readMarker(l.home.path, l.home.storageID())
	if err != nil || !present || current != marker {
		return resourceFailure("lease_marker_conflict")
	}
	if err := os.Remove(filepath.Join(l.home.path, markerName)); err != nil {
		return resourceFailure("lease_marker_remove_failed")
	}
	if err := l.lock.Close(); err != nil {
		return resourceFailure("home_lock_close_failed")
	}
	l.closed = true
	l.home.manager.logV2("released", l.home, marker, string(state), "none")
	return nil
}
