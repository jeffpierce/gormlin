package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RenewAgentPresence(ctx context.Context, cmd seam.AgentPresenceRenewCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.RegistrationID == "" {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_renew_invalid", "The presence renewal is incomplete.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	view, err := readPresence(ctx, cmd.RegistrationID)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	if view.State != seam.PresenceRegistered {
		// The lease ran out or was withdrawn; renewing registers it again from now.
		s.log.Info("conversation: agent presence renewed from a lapsed lease", "module", "conversation", "command_id", cmd.CommandID,
			"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "prior_state", view.State,
			"decision", "register_again", "cause", "lease_not_registered")
	}
	view.State, view.WithdrawnAt = seam.PresenceRegistered, nil
	view.LeaseRevision++
	view.ExpiresAt = now.Add(time.Duration(cmd.LeaseSeconds) * time.Second)
	view.RenewedAt, view.ObservedAt = now, now
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRenewAction, Registration: view, CreatedAt: now}
	s.log.Debug("conversation: agent presence renewed", "module", "conversation", "command_id", cmd.CommandID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID,
		"lease_revision", view.LeaseRevision)
	return out, nil
}

func (s *Store) WithdrawAgentPresence(ctx context.Context, cmd seam.AgentPresenceWithdrawCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.RegistrationID == "" {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_withdraw_invalid", "The presence withdrawal is incomplete.")
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	view, err := readPresence(ctx, cmd.RegistrationID)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	if view.State == seam.PresenceWithdrawn {
		s.log.Info("conversation: agent presence withdraw applied", "module", "conversation", "command_id", cmd.CommandID,
			"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "decision", "already_withdrawn",
			"cause", "registration_withdrawn_earlier")
		return seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceWithdrawAction,
			Registration: view, CreatedAt: now}, nil
	}
	// A lapsed lease is withdrawn as well, so it never reads as present again.
	view.State = seam.PresenceWithdrawn
	view.WithdrawnAt = &now
	view.ObservedAt = now
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceWithdrawAction, Registration: view, CreatedAt: now}
	s.log.Info("conversation: agent presence withdrawn", "module", "conversation", "command_id", cmd.CommandID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID,
		"lease_revision", view.LeaseRevision)
	return out, nil
}

// readPresence reads one registration. A lease past its expiry, or one whose
// host endpoint is closed or replaced, reads as expired.
func readPresence(ctx context.Context, id seam.OpaqueID) (seam.AgentPresenceView, error) {
	hub.mu.Lock()
	v, ok := hub.presence[id]
	hub.mu.Unlock()
	if !ok {
		return seam.AgentPresenceView{}, catalogError(seam.CodePresenceRegistration, "presence_missing", "The presence registration does not exist.")
	}
	return observePresence(ctx, v)
}

func observePresence(ctx context.Context, v seam.AgentPresenceView) (seam.AgentPresenceView, error) {
	closed, err := endpointState(ctx, v.Endpoint)
	var typed seam.TypedError
	if err != nil {
		if !asTyped(err, &typed) {
			return v, err
		}
		closed = true // replaced endpoint
	}
	v.ObservedAt = time.Now().UTC()
	if closed || (v.State == seam.PresenceRegistered && !v.ExpiresAt.After(v.ObservedAt)) {
		v.State = seam.PresenceExpiredUnobserved
	}
	return v, nil
}
