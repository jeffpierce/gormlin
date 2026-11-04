package codex

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// Registration belongs to this acquired invocation. This wrapper closes it
// before the embedded transport can release the participant/native home.
type managedLiveTransport struct {
	*managedTransport
	participant         *managedbroker.Participant
	registration        seam.ProviderLiveControlRegistration
	releaseRegistration func()
	ctx                 context.Context
	cancel              context.CancelFunc
	done                chan struct{}
	publishNow          chan chan error
	err                 error
}

func registerManagedLiveControl(ctx context.Context, hooks *seam.ProviderLiveControlHooks, p *managedbroker.Participant, transport *managedTransport) (*managedLiveTransport, error) {
	if hooks.Register == nil {
		return nil, managedFailure("live_registration_missing")
	}
	release, err := p.RetainLiveRegistration()
	if err != nil {
		return nil, err
	}
	registered := false
	defer func() {
		if !registered {
			p.RevokeLiveControl()
			release()
		}
	}()
	registerCtx, registerCancel := context.WithTimeout(ctx, 5*time.Second)
	registration, err := hooks.Register(registerCtx, p)
	if err == nil {
		err = registerCtx.Err()
	}
	registerCancel()
	if err != nil {
		if registration != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = errors.Join(err, registration.Close(closeCtx, "registration_failed"))
			closeCancel()
		}
		return nil, err
	}
	if registration == nil {
		return nil, managedFailure("live_registration_missing")
	}
	ownerCtx, cancel := context.WithCancel(context.Background())
	live := &managedLiveTransport{managedTransport: transport, participant: p, registration: registration, releaseRegistration: release, ctx: ownerCtx, cancel: cancel, done: make(chan struct{}), publishNow: make(chan chan error)}
	registered = true
	go live.publishChanges()
	return live, nil
}

func (t *managedLiveTransport) publishChanges() {
	defer close(t.done)
	var revision uint64
	for {
		state, changed := t.participant.LiveControlObservation()
		if state.Revision != revision {
			if t.publish(state) != nil {
				return
			}
			revision = state.Revision
			continue
		}
		select {
		case <-t.ctx.Done():
			return
		case <-changed:
		case reply := <-t.publishNow:
			state = t.participant.Snapshot()
			var err error
			if state.Revision != revision {
				err = t.publish(state)
				revision = state.Revision
			}
			reply <- err
			if err != nil {
				return
			}
		}
	}
}

func (t *managedLiveTransport) publish(state seam.ProviderLiveState) error {
	ctx, cancel := context.WithTimeout(t.ctx, 5*time.Second)
	defer cancel()
	if err := t.registration.Publish(ctx, state); err != nil {
		if t.ctx.Err() != nil {
			return err
		}
		t.err = err
		t.participant.RevokeLiveControl()
		t.log.Warn("managed live control publication failed", "module", "provider.codex.managed", "receipt", true,
			"pid", t.participant.PID(), "participant_id", state.ParticipantID, "revision", state.Revision, "cause_type", "live_publication_failed", "effect", "live control for this turn revoked")
		return err
	}
	return nil
}

func (t *managedLiveTransport) qualify(ctx context.Context, session seam.ProviderSession) error {
	if err := t.participant.QualifyLiveControl(session); err != nil {
		return err
	}
	reply := make(chan error, 1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		return t.publicationFailure()
	case t.publishNow <- reply:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		return t.publicationFailure()
	case err := <-reply:
		return err
	}
}

func (t *managedLiveTransport) publicationFailure() error {
	if t.err != nil {
		return t.err
	}
	return managedFailure("live_publication_closed")
}

func (t *managedLiveTransport) Close() error {
	t.participant.RevokeLiveControl()
	t.cancel()
	<-t.done
	state := t.participant.Snapshot()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := t.registration.Close(ctx, state.Reason)
	cancel()
	t.releaseRegistration()
	err = errors.Join(err, t.err)
	if err != nil {
		t.log.Warn("managed live control registration close failed", "module", "provider.codex.managed", "receipt", true,
			"pid", t.participant.PID(), "participant_id", state.ParticipantID, "cause_type", "live_registration_close_failed")
	}
	return errors.Join(err, t.managedTransport.Close())
}
