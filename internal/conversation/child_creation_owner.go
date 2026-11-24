package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A fresh child is visible before its assignment is retained. This bounded
// host-local owner closes that live interval without holding a mutex or a
// lifecycle lease across external retention, activation, or notifications.
const maxChildCreationOwners = 1024

type childCreationKey struct {
	homes *homes.Homes
	id    seam.OpaqueID
}

type childCreationOwner struct {
	key       childCreationKey
	admission seam.ChildAdmission
	possible  bool
}

var childCreations = struct {
	sync.Mutex
	byKey    map[childCreationKey]*childCreationOwner
	byOrigin map[childCreationKey]*childCreationOwner
}{byKey: make(map[childCreationKey]*childCreationOwner), byOrigin: make(map[childCreationKey]*childCreationOwner)}

func beginChildCreation(h *homes.Homes, id seam.OpaqueID) (*childCreationOwner, error) {
	if h == nil || id == "" {
		return nil, admissionProtocol("child_creation_identity", "The new child conversation identity is unavailable.")
	}
	key := childCreationKey{h, id}
	childCreations.Lock()
	defer childCreations.Unlock()
	if childCreations.byKey[key] != nil || len(childCreations.byKey) >= maxChildCreationOwners {
		return nil, journalError(seam.CodeRouteUnavailable, "child_creation_capacity", "A child conversation is still being created. Retry later.")
	}
	owner := &childCreationOwner{key: key}
	childCreations.byKey[key] = owner
	return owner, nil
}

// markPossible must precede any job write or external owner callback. An
// error or panic after this point retains the owner until exact recovery.
func (owner *childCreationOwner) markPossible(admission seam.ChildAdmission) error {
	childCreations.Lock()
	defer childCreations.Unlock()
	origin := childCreationKey{owner.key.homes, admission.WorkOriginID}
	if childCreations.byKey[owner.key] != owner || admission.Child.ConversationID != owner.key.id || admission.WorkOriginID == "" || childCreations.byOrigin[origin] != nil {
		return admissionConflict("child_creation_changed", "The child creation identity is already in use.")
	}
	owner.admission = admission
	owner.possible = true
	childCreations.byOrigin[origin] = owner
	return nil
}

// finish and complete end the creation; either wakes archive and delete
// waiters held behind it.
func (owner *childCreationOwner) finish() {
	defer announceQuietChange()
	childCreations.Lock()
	defer childCreations.Unlock()
	if childCreations.byKey[owner.key] == owner && !owner.possible {
		delete(childCreations.byKey, owner.key)
	}
}

func (owner *childCreationOwner) complete() {
	defer announceQuietChange()
	childCreations.Lock()
	defer childCreations.Unlock()
	if childCreations.byKey[owner.key] == owner {
		delete(childCreations.byKey, owner.key)
		delete(childCreations.byOrigin, childCreationKey{owner.key.homes, owner.admission.WorkOriginID})
	}
}

func childCreationPending(h *homes.Homes, id seam.OpaqueID) bool {
	childCreations.Lock()
	defer childCreations.Unlock()
	return childCreations.byKey[childCreationKey{h, id}] != nil
}

func (s *Store) childCreationOriginPending(origin seam.OpaqueID) bool {
	childCreations.Lock()
	defer childCreations.Unlock()
	return childCreations.byOrigin[childCreationKey{s.homes, origin}] != nil
}

func qualifyChildCreationRecovery(h *homes.Homes, admission seam.ChildAdmission) error {
	childCreations.Lock()
	defer childCreations.Unlock()
	owner := childCreations.byKey[childCreationKey{h, admission.Child.ConversationID}]
	if byOrigin := childCreations.byOrigin[childCreationKey{h, admission.WorkOriginID}]; byOrigin != nil && byOrigin != owner {
		return admissionConflict("child_creation_changed", "The pending child origin belongs to a different retained admission.")
	}
	if owner != nil && (!owner.possible || !reflect.DeepEqual(owner.admission, admission)) {
		return admissionConflict("child_creation_changed", "The pending child creation belongs to a different retained admission.")
	}
	return nil
}

// A later exact recovery may clear an uncertain live owner only after the
// same active assignment has been synced and rechecked under its job owner.
func (s *Store) confirmRecoveredChildCreation(ctx context.Context, admission seam.ChildAdmission, qualification time.Duration) {
	started := time.Now()
	var ownerOperation, retainedRead, replacement time.Duration
	outcome, cause := "unconfirmed", ""
	step := "match_creation_owner"
	defer func() {
		s.noteChildPersistence(ctx, admission, "confirmation", time.Since(started), cause,
			"outcome", outcome, "last_step", step, "assignment_qualification_ms", qualification.Milliseconds(),
			"owner_operation_ms", ownerOperation.Milliseconds(), "retained_read_ms", retainedRead.Milliseconds(),
			"replacement_ms", replacement.Milliseconds())
	}()
	key := childCreationKey{s.homes, admission.Child.ConversationID}
	childCreations.Lock()
	owner := childCreations.byKey[key]
	match := owner != nil && owner.possible && reflect.DeepEqual(owner.admission, admission)
	childCreations.Unlock()
	if !match {
		outcome, cause = "skipped", "no_matching_creation_owner"
		return
	}
	step = "owner_operation"
	mark := time.Now()
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(admission.WorkOriginID))
	ownerOperation = time.Since(mark)
	if err != nil {
		cause = childPersistenceCause(err)
		return
	}
	defer finish()
	step = "retained_read"
	mark = time.Now()
	job, archived, err := s.homes.Jobs.ReadRetained(string(admission.WorkOriginID))
	retainedRead = time.Since(mark)
	var retained childOriginRecord
	switch {
	case err != nil:
		cause = childPersistenceCause(err)
	case archived:
		cause = "retained_child_archived"
	case job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil:
		cause = "invalid_retained_child_assignment"
	case !reflect.DeepEqual(retained.Admission, admission):
		cause = "retained_child_changed"
	}
	if cause != "" {
		return
	}
	step = "confirm_replacement"
	mark = time.Now()
	confirmed, err := s.homes.Jobs.ConfirmActiveReplacement(ctx, job)
	replacement = time.Since(mark)
	if err != nil {
		cause = childPersistenceCause(err)
		return
	}
	if !confirmed {
		cause = "replacement_unconfirmed"
		return
	}
	step = "complete_creation"
	owner.complete()
	outcome = "confirmed"
}
