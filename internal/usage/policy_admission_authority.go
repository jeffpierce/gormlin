package usage

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PolicyAdmissionAuthority composes the conversation owner's durable grant and
// cancellation fences with usage's existing write. It performs no provider I/O.
type PolicyAdmissionAuthority struct {
	Preview         func(context.Context, *ledger.ReadTx, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error)
	Prepare         func(context.Context, *ledger.WriteTx, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error)
	Finalize        func(context.Context, *ledger.WriteTx, seam.UsageAttemptView, seam.PolicyParkPreparation) error
	GuardEffect     func(context.Context, *ledger.WriteTx, seam.UsageAttemptView) error
	ObserveDispatch func(context.Context, *ledger.WriteTx, seam.UsageAttemptView) error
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

func (s *Store) preparePolicyAdmission(ctx context.Context, tx *ledger.WriteTx, attribution seam.UsageAttribution, preparation *seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if preparation == nil {
		return nil, nil
	}
	if s.policyAdmission == nil {
		if preparation.Resume != nil {
			return nil, errors.New("usage: exact policy resume authority is unavailable")
		}
		return nil, nil
	}
	authorization, err := s.policyAdmission.Prepare(ctx, tx, attribution, *preparation)
	if err != nil || authorization == nil {
		if err == nil && preparation.Resume != nil {
			err = errors.New("usage: resume did not qualify an exact boundary authorization")
		}
		return nil, err
	}
	// The immutable attempt projection must not share mutable callback slices.
	raw, err := json.Marshal(authorization)
	if err != nil {
		return nil, err
	}
	var captured seam.PolicyAdmissionAuthorization
	if err := json.Unmarshal(raw, &captured); err != nil {
		return nil, err
	}
	return &captured, nil
}

func (s *Store) guardPolicyEffect(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView) error {
	if s.policyAdmission == nil {
		return nil
	}
	return s.policyAdmission.GuardEffect(ctx, tx, view)
}
