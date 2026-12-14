package conversation

import (
	"context"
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

// completeRecoveredChildCreation ends the creation owner of a child whose
// assignment this recovery has just retained, so an archive waiting on that
// creation goes ahead. The recovery's admission is not compared with the one
// the creation recorded. possible is set by markPossible before the creation's
// first job write or owner callback, not when the creation ends: an owner
// without it has written nothing and is left to finish or complete itself;
// an owner with it is completed here even if its creation has not returned.
func (s *Store) completeRecoveredChildCreation(ctx context.Context, admission seam.ChildAdmission, qualification time.Duration) {
	started := time.Now()
	childCreations.Lock()
	owner := childCreations.byKey[childCreationKey{s.homes, admission.Child.ConversationID}]
	possible := owner != nil && owner.possible
	childCreations.Unlock()
	outcome, cause := "completed", ""
	switch {
	case owner == nil:
		outcome, cause = "skipped", "no_creation_owner"
	case !possible:
		outcome, cause = "skipped", "creation_still_running"
	default:
		owner.complete()
	}
	s.noteChildPersistence(ctx, admission, "creation_complete", time.Since(started), cause,
		"outcome", outcome, "assignment_qualification_ms", qualification.Milliseconds())
}
