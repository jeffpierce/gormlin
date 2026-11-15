package usage

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PolicyAdmissionAuthority composes the conversation owner's durable grant and
// cancellation fences with usage's existing write. It performs no provider I/O.
type PolicyAdmissionAuthority struct {
	Preview         func(context.Context, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error)
	Prepare         func(context.Context, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error)
	Finalize        func(context.Context, seam.UsageAttemptView, seam.PolicyParkPreparation) error
	GuardEffect     func(context.Context, seam.UsageAttemptView) error
	ObserveDispatch func(context.Context, seam.UsageAttemptView) error
}

// SetPolicyAdmissionAuthority installs all four boundaries together before the
// store is published. Legacy isolated stores retain their existing nil path.
func (s *Store) SetPolicyAdmissionAuthority(authority PolicyAdmissionAuthority) error {
	if s.policyAdmission != nil || authority.Prepare == nil || authority.Finalize == nil ||
		authority.GuardEffect == nil || authority.ObserveDispatch == nil {
		return errors.New("usage: complete policy admission authority must be installed once")
	}
	s.policyAdmission = &authority
	return nil
}

func (s *Store) preparePolicyAdmission(ctx context.Context, attribution seam.UsageAttribution, preparation *seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if preparation == nil {
		return nil, nil
	}
	if s.policyAdmission == nil {
		if preparation.Resume != nil {
			return nil, errors.New("usage: exact policy resume authority is unavailable")
		}
		return nil, nil
	}
	authorization, err := s.policyAdmission.Prepare(ctx, attribution, *preparation)
	if err != nil || authorization == nil {
		if err == nil && preparation.Resume != nil {
			err = errors.New("usage: resume did not qualify an exact boundary authorization")
		}
		return nil, err
	}
	// The immutable attempt projection must not share mutable callback slices.
	// Use the same value copy as Preview, preserving nil/empty collections and
	// timestamps so a stable authorization does not trigger endless recapture.
	return cloneUsageData(authorization), nil
}

func (s *Store) guardPolicyEffect(ctx context.Context, view seam.UsageAttemptView) error {
	if s.policyAdmission == nil {
		return nil
	}
	return s.policyAdmission.GuardEffect(ctx, view)
}

func (s *Store) finalizePolicyAdmission(ctx context.Context, view seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
	err := s.policyAdmission.Finalize(ctx, view, p)
	// The conversation owner emits this exact result before touching a grant.
	// Reprice with its new authorization. All cancellation, missing-source and
	// uncertain persistence errors remain terminal here, never replayed.
	if typed, ok := err.(seam.TypedError); ok && typed.Code == seam.CodeProtocolUnqualified &&
		typed.UnderlyingCause.Source == "conversation.journal" && typed.UnderlyingCause.Type == "policy_admission_authorization_changed" {
		s.log.Info("usage: authorization changed before finalization", "module", "usage", "operation_id", view.Attribution.OperationID,
			"attempt_id", view.Attribution.AttemptID, "grant_consumed", false, "provider_dispatch_attempted", false)
		return errMoneyAdmissionChanged
	}
	return err
}
