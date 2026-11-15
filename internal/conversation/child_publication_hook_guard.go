package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A result has only one publication owner at a time. In particular, a hook
// may reenter publication without waiting for the owner that invoked it.
var childPublicationOwners = struct {
	sync.Mutex
	active       map[childPublicationOwnerKey]struct{}
	quietPending map[childPublicationOwnerKey]*pendingQuietPublication
	quietBytes   int
}{active: make(map[childPublicationOwnerKey]struct{}), quietPending: make(map[childPublicationOwnerKey]*pendingQuietPublication)}

type pendingQuietPublication struct {
	store    *jobfiles.Store
	producer seam.WorkProducerIdentity
	identity [32]byte
	command  []byte
	parent   seam.OpaqueID
	rec      childQuietResult
	attempt  jobfiles.Job
	pin      *jobfiles.FinalizationPin
	release  func()
}

type childPublicationOwnerKey struct {
	state  *childState
	result seam.OpaqueID
}

func beginChildPublication(st *childState, result seam.OpaqueID) (func(), error) {
	return claimChildPublication(st, result, false)
}

func claimChildPublication(st *childState, result seam.OpaqueID, allowPending bool) (func(), error) {
	key := childPublicationOwnerKey{state: st, result: result}
	childPublicationOwners.Lock()
	if _, pending := childPublicationOwners.quietPending[key]; pending && !allowPending {
		childPublicationOwners.Unlock()
		return nil, journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The earlier quiet result could not be confirmed; reconcile its saved state before retrying.")
	}
	if _, exists := childPublicationOwners.active[key]; exists || len(childPublicationOwners.active) >= 1024 {
		childPublicationOwners.Unlock()
		return nil, journalError(seam.CodeRouteUnavailable, "child_publication_in_progress", "This child result publication is still in progress; retry.")
	}
	childPublicationOwners.active[key] = struct{}{}
	childPublicationOwners.Unlock()
	return func() {
		childPublicationOwners.Lock()
		delete(childPublicationOwners.active, key)
		childPublicationOwners.Unlock()
	}, nil
}

// The exact quiet receipt is retained before attempting its job write. An
// error or panic leaves it held; only confirmed persistence and projection
// allow another publication attempt. This does not infer that an unchanged
// preimage proves the attempted write had no effect.
func holdQuietPublication(st *childState, store *jobfiles.Store, producer seam.WorkProducerIdentity, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation, rec childQuietResult) error {
	identity, err := quietPublicationIdentity(producer, cmd, obs)
	if err != nil {
		return err
	}
	frozen, err := freezeQuietPublicationCommand(cmd)
	if err != nil {
		return err
	}
	key := childPublicationOwnerKey{state: st, result: rec.ResultID}
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	if _, exists := childPublicationOwners.quietPending[key]; exists || len(childPublicationOwners.quietPending) >= 1024 || len(frozen) > 2*filestore.MaxFileBytes-childPublicationOwners.quietBytes {
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "A quiet result requires reconciliation before publication can continue.")
	}
	childPublicationOwners.quietPending[key] = &pendingQuietPublication{store: store, producer: producer, identity: identity, command: frozen, parent: obs.Parent.ConversationID, rec: rec}
	childPublicationOwners.quietBytes += len(frozen)
	return nil
}

func freezeQuietPublicationCommand(cmd seam.ChildResultPublishCommand) ([]byte, error) {
	publication := canonicalChildPublication{Action: "child-result-publish", ChildResultPublishCommand: cmd}
	if a := cmd.OriginalAttachment; a != nil {
		publication.OriginalAttachment = &canonicalAttachment{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	raw, err := json.Marshal(publication)
	if err != nil || len(raw) > seam.MaxWorkCommandBytes {
		return nil, journalError(seam.CodeRouteUnavailable, "child_quiet_identity_unavailable", "The quiet publication command cannot be retained for recovery.")
	}
	return raw, nil
}

func quietPublicationIdentity(producer seam.WorkProducerIdentity, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation) ([32]byte, error) {
	publication := canonicalChildPublication{Action: "child-result-publish", ChildResultPublishCommand: cmd}
	if a := cmd.OriginalAttachment; a != nil {
		publication.OriginalAttachment = &canonicalAttachment{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	raw, err := json.Marshal(struct {
		Producer    seam.WorkProducerIdentity
		Command     canonicalChildPublication
		Observation seam.ChildResultObservation
	}{producer, publication, obs})
	if err != nil || len(raw) > 2*filestore.MaxFileBytes {
		return [32]byte{}, journalError(seam.CodeRouteUnavailable, "child_quiet_identity_unavailable", "The quiet result identity cannot be retained for recovery.")
	}
	return sha256.Sum256(raw), nil
}

func prepareQuietAttempt(st *childState, result seam.OpaqueID, attempted jobfiles.Job) error {
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	entry := childPublicationOwners.quietPending[childPublicationOwnerKey{state: st, result: result}]
	if entry == nil || entry.attempt.ID != "" || len(attempted.Body) > 2*filestore.MaxFileBytes-childPublicationOwners.quietBytes {
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The quiet result cannot retain its exact write attempt; retry after recovery.")
	}
	attempted.Body = append([]byte(nil), attempted.Body...)
	entry.attempt = attempted
	childPublicationOwners.quietBytes += len(attempted.Body)
	return nil
}

func pendingQuietForRetry(st *childState, store *jobfiles.Store, producer seam.WorkProducerIdentity, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation) (*pendingQuietPublication, error) {
	key := childPublicationOwnerKey{state: st, result: cmd.ResultID}
	childPublicationOwners.Lock()
	entry := childPublicationOwners.quietPending[key]
	childPublicationOwners.Unlock()
	if entry == nil {
		return nil, nil
	}
	identity, err := quietPublicationIdentity(producer, cmd, obs)
	if err != nil {
		return nil, err
	}
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	if childPublicationOwners.quietPending[key] != entry {
		return nil, journalError(seam.CodeRouteUnavailable, "child_quiet_write_changed", "The quiet publication changed; retry.")
	}
	if (entry.store != store && (entry.store == nil || !entry.store.SameAuthority(store))) || entry.producer != producer || entry.identity != identity {
		return nil, admissionConflict("child_quiet_request_changed", "The pending quiet result belongs to a different publication request or owner.")
	}
	copy := *entry
	copy.attempt.Body = append([]byte(nil), entry.attempt.Body...)
	copy.command = append([]byte(nil), entry.command...)
	return &copy, nil
}

func detachQuietPublication(st *childState, result seam.OpaqueID) func() {
	childPublicationOwners.Lock()
	key := childPublicationOwnerKey{state: st, result: result}
	var cleanup func()
	if entry := childPublicationOwners.quietPending[key]; entry != nil {
		childPublicationOwners.quietBytes -= len(entry.attempt.Body) + len(entry.command)
		delete(childPublicationOwners.quietPending, key)
		cleanup = func() {
			if entry.pin != nil {
				entry.pin.Close()
			}
			if entry.release != nil {
				entry.release()
			}
		}
	}
	childPublicationOwners.Unlock()
	return cleanup
}

func releaseQuietPublication(st *childState, result seam.OpaqueID) {
	if cleanup := detachQuietPublication(st, result); cleanup != nil {
		cleanup()
	}
}

func attachQuietAuthority(st *childState, result seam.OpaqueID, pin *jobfiles.FinalizationPin, release func()) error {
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	entry := childPublicationOwners.quietPending[childPublicationOwnerKey{state: st, result: result}]
	if entry == nil || entry.pin != nil || pin == nil || release == nil {
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The quiet result authority is unavailable.")
	}
	entry.pin, entry.release = pin, release
	return nil
}

// A later wake must not silently omit a quiet disposition whose job write may
// already have landed. Other child origins remain independently publishable.
func checkQuietPublicationOrigin(st *childState, origin seam.OpaqueID) error {
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	for key, entry := range childPublicationOwners.quietPending {
		if key.state == st && entry.rec.ChildWorkOriginID == origin {
			return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "An earlier quiet result needs reconciliation before this child's publication can continue.")
		}
	}
	return nil
}

// Known pending descendants are not the generic unreadable-count case. A
// parent must not publish a decision that reports their uncertain work as zero.
func checkQuietDescendants(st *childState, conversations map[seam.OpaqueID]bool) error {
	childPublicationOwners.Lock()
	defer childPublicationOwners.Unlock()
	for key, entry := range childPublicationOwners.quietPending {
		if key.state == st && (conversations[entry.parent] || conversations[seam.OpaqueID(entry.attempt.Owner.ConversationID)]) {
			return journalError(seam.CodeRouteUnavailable, "child_quiet_descendant_unconfirmed", "A child's quiet result needs reconciliation before outstanding work can be counted.")
		}
	}
	return nil
}

// Called only with publishMu held. Durable publication/quiet intent and the
// result owner fence remain in place while the callback runs. Reacquisition on
// error or panic preserves the caller's deferred unlock and retry semantics.
func runChildPublicationHook(ctx context.Context, st *childState, hook func(context.Context, seam.ChildResultDisposition) error, disposition seam.ChildResultDisposition) error {
	st.publishMu.Unlock()
	defer st.publishMu.Lock()
	return hook(ctx, disposition)
}
