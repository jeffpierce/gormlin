package conversation

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GuardLatestChildWorkCancellation protects only the message owner's short
// cancellation flag commit. The caller must release it before callbacks.
func (s *Store) GuardLatestChildWorkCancellation(ctx context.Context, producer *WorkProducer, origin, operation seam.OpaqueID, guard ChildControlGuard) (func(), error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	if operation == "" {
		return nil, admissionProtocol("child_control_guard_missing", "The exact child control authority is unavailable.")
	}
	st, err := s.childStateEntry()
	if err != nil {
		return nil, err
	}
	admission, live := s.liveChildStopAdmission(st, origin)
	if !live || admission.WorkOriginID != origin || admission.Producer != producer.identity {
		return nil, admissionConflict("child_control_latest_changed", "The requested operation is not the exact latest child invocation.")
	}
	if _, err := loadOriginForIdentity(ctx, producer.identity, origin); err != nil {
		return nil, err
	}
	finish, err := beginPendingSensitiveChildControl(st.root, origin)
	if err != nil {
		return nil, err
	}
	transferredOwner := false
	defer func() {
		if !transferredOwner {
			finish()
		}
	}()
	check, releaseScope, err := acquireChildControlGuard(ctx, guard)
	if err != nil {
		if releaseScope != nil {
			releaseScope()
		}
		return nil, err
	}
	if guard != nil && (releaseScope == nil || check == nil) {
		if releaseScope != nil {
			releaseScope()
		}
		return nil, admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
	}
	b := workAdmissionBoundaryFor(origin)
	b.mu.Lock()
	var unlockRevision func()
	transferred := false
	defer func() {
		if !transferred {
			if unlockRevision != nil {
				unlockRevision()
			}
			b.mu.Unlock()
			if releaseScope != nil {
				releaseScope()
			}
		}
	}()
	var qualificationErr error
	var latestChanged bool
	if b.pending != nil {
		qualificationErr = unsettledWorkAdmission(b.pending.operation, admissionProtocol("child_control_pending", "The child admission is still settling."))
	} else {
		work.mu.Lock()
		entry, found := work.latestInvocationLocked(origin)
		work.mu.Unlock()
		if !found || entry.Invocation.WorkOriginID != origin || entry.OperationID != string(operation) || entry.Invocation.Accepted.OperationID != operation {
			qualificationErr = admissionConflict("child_control_latest_changed", "The requested operation is not the exact latest child invocation.")
		} else {
			var retained seam.AcceptedOrigin
			latestChanged = json.Unmarshal([]byte(entry.OriginJSON), &retained) != nil || retained.Kind != "work" || retained.Work == nil || retained.Work.WorkOriginID != origin ||
				retained.Work.InvocationID != entry.Invocation.InvocationID || retained.Work.Producer != producer.identity || retained.ConversationID != entry.Invocation.Accepted.ConversationID
		}
	}
	if check != nil {
		unlockRevision, err = check()
		if err != nil || unlockRevision == nil {
			if err != nil {
				return nil, err
			}
			return nil, admissionProtocol("child_control_guard_missing", "The child control revision is unavailable.")
		}
	}
	if qualificationErr != nil {
		return nil, qualificationErr
	}
	if latestChanged && s.log != nil {
		s.log.Info("conversation.child.cancel_noop", "receipt", true, "module", "conversation",
			"work_origin_id", origin, "operation_id", operation, "cause_type", "latest_invocation_changed")
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			defer finish()
			if unlockRevision != nil {
				unlockRevision()
			}
			b.mu.Unlock()
			if releaseScope != nil {
				releaseScope()
			}
		})
	}
	transferred = true
	transferredOwner = true
	return release, nil
}
