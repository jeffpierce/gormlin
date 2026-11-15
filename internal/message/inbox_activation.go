package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (a *Authority) ResumePendingInbox(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	if ctx == nil {
		return errors.New("conversation inbox activation context unavailable")
	}
	store, ok := a.store.(seam.InboxActivationStore)
	if !ok {
		return errors.New("conversation inbox activation store unavailable")
	}
	// A failed legacy-inbox adoption leaves the rest intact. It must not prevent already
	// admitted inbox input in independent conversations from being activated.
	adoptionErr := store.AdoptLegacyInbox(ctx, endpoint)
	owners, err := store.ListPendingInboxOwners(ctx, endpoint)
	if err != nil {
		return errors.Join(adoptionErr, err)
	}
	failures := []error{adoptionErr}
	for _, owner := range owners {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.resumeInbox(ctx, owner); err != nil {
			a.log.Warn("message: inbox activation deferred", "effect", "queued inbox items wait until activation is retried", "module", "message", "conversation_id", owner.ConversationID, "cause", typedCauseType(err))
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (a *Authority) ResumeInbox(coord seam.AttachmentCoordinate) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.resumeInbox(ctx, coord); err != nil {
		a.log.Warn("message: inbox recovery observation failed", "effect", "queued inbox items wait until recovery is retried", "module", "message", "conversation_id", coord.ConversationID, "cause", typedCauseType(err))
	}
}

func (a *Authority) resumeInbox(ctx context.Context, coord seam.AttachmentCoordinate) (returnedErr error) {
	a.rememberInboxOwner(coord)
	if handled, err := a.reconcilePendingInboxStart(ctx, coord); handled || err != nil {
		return err
	}
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return errors.New("conversation inbox authority is closing")
	}
	if a.inboxPumps[coord.ConversationID] {
		a.mu.Unlock()
		return nil
	}
	for _, op := range a.inFlight {
		if op.conversationID == coord.ConversationID {
			a.mu.Unlock()
			return nil
		}
	}
	if a.inboxPumps == nil {
		a.inboxPumps = map[seam.OpaqueID]bool{}
	}
	a.inboxPumps[coord.ConversationID] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.inboxPumps, coord.ConversationID)
		delete(a.inboxRerun, coord.ConversationID)
		a.mu.Unlock()
		if returnedErr == nil {
			a.scheduleInbox(coord.ConversationID)
		}
	}()
	if store, ok := a.store.(seam.InboxStore); ok {
		return store.RecoverInbox(ctx, coord.ConversationID, nil)
	}
	return errors.New("conversation inbox recovery store unavailable")
}

func (a *Authority) scheduleInbox(id seam.OpaqueID) {
	if _, ok := a.store.(seam.InboxStore); !ok {
		return
	}
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return
	}
	if a.inboxPumps[id] {
		if a.inboxRerun == nil {
			a.inboxRerun = map[seam.OpaqueID]bool{}
		}
		a.inboxRerun[id] = true
		a.mu.Unlock()
		return
	}
	for _, op := range a.inFlight {
		if op.conversationID == id && !op.terminal {
			a.mu.Unlock()
			return
		}
	}
	coord, known := a.inboxOwners[id]
	if !known {
		a.mu.Unlock()
		return
	}
	if a.inboxPumps == nil {
		a.inboxPumps = map[seam.OpaqueID]bool{}
	}
	a.inboxPumps[id] = true
	a.activeWG.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.activeWG.Done()
		defer func() {
			a.mu.Lock()
			again := a.inboxRerun[id]
			delete(a.inboxPumps, id)
			delete(a.inboxRerun, id)
			a.mu.Unlock()
			if again {
				a.scheduleInbox(id)
			}
		}()
		a.startInboxTurn(coord)
	}()
}
