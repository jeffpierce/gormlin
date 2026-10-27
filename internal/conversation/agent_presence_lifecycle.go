package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RenewAgentPresence(ctx context.Context, cmd seam.AgentPresenceRenewCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.RegistrationID == "" || cmd.ExpectedLeaseRevision < 1 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_renew_invalid", "The presence renewal is incomplete.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return out, err
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	view, err := readPresenceTx(ctx, nil, cmd.RegistrationID, cmd.Endpoint.PrincipalID)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	if view.Endpoint != cmd.Endpoint || view.State != seam.PresenceRegistered || view.LeaseRevision != cmd.ExpectedLeaseRevision || !view.ExpiresAt.After(now) {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_lease_stale", "The presence lease is retired, expired, or has changed.")
	}
	view.LeaseRevision++
	view.ExpiresAt = now.Add(time.Duration(cmd.LeaseSeconds) * time.Second)
	view.RenewedAt, view.ObservedAt = now, now
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRenewAction, Registration: view, CreatedAt: now}
	s.log.Debug("conversation: agent presence renewed", "module", "conversation", "command_id", cmd.CommandID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "endpoint_generation", cmd.Endpoint.Generation,
		"lease_revision", view.LeaseRevision)
	return out, nil
}

func (s *Store) WithdrawAgentPresence(ctx context.Context, cmd seam.AgentPresenceWithdrawCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.RegistrationID == "" || cmd.ExpectedLeaseRevision < 1 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_withdraw_invalid", "The presence withdrawal is incomplete.")
	}
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return out, err
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	view, err := readPresenceTx(ctx, nil, cmd.RegistrationID, cmd.Endpoint.PrincipalID)
	if err != nil {
		return out, err
	}
	if view.Endpoint != cmd.Endpoint || view.State != seam.PresenceRegistered || view.LeaseRevision != cmd.ExpectedLeaseRevision {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_withdraw_stale", "The presence registration is retired or has changed.")
	}
	now := time.Now().UTC()
	view.State = seam.PresenceWithdrawn
	view.WithdrawnAt = &now
	view.ObservedAt = now
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceWithdrawAction, Registration: view, CreatedAt: now}
	s.log.Info("conversation: agent presence withdrawn", "module", "conversation", "command_id", cmd.CommandID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "endpoint_generation", cmd.Endpoint.Generation,
		"lease_revision", view.LeaseRevision)
	return out, nil
}

// readPresenceTx reads one registration. A lease past its expiry, or one whose
// host endpoint is closed or replaced, reads as expired_unknown.
func readPresenceTx(ctx context.Context, _ catalogReader, id, principal seam.OpaqueID) (seam.AgentPresenceView, error) {
	hub.mu.Lock()
	v, ok := hub.presence[id]
	hub.mu.Unlock()
	if !ok || v.PrincipalID != principal {
		return seam.AgentPresenceView{}, catalogError(seam.CodePresenceRegistration, "presence_missing", "The presence registration does not exist for this principal.")
	}
	return observePresence(ctx, v)
}

func observePresence(ctx context.Context, v seam.AgentPresenceView) (seam.AgentPresenceView, error) {
	closed, err := endpointStateTx(ctx, nil, v.Endpoint)
	var typed seam.TypedError
	if err != nil {
		if !asTyped(err, &typed) {
			return v, err
		}
		closed = true // replaced or unknown incarnation
	}
	v.ObservedAt = time.Now().UTC()
	if closed || (v.State == seam.PresenceRegistered && !v.ExpiresAt.After(v.ObservedAt)) {
		v.State = seam.PresenceExpiredUnknown
	}
	return v, nil
}
