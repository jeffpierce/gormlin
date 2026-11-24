package provideractivation

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/config"
)

// ProviderSettlement retains exactly one caller's pending outcome even when
// another coordinator entry point reconciles it first. It is process-local.
type ProviderSettlement struct {
	authority *Authority
	pending   *pendingProvider
}

type pendingProviderError struct {
	cause      error
	settlement *ProviderSettlement
}

func (e *pendingProviderError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return "Gormlin is checking which provider settings were saved"
}
func (e *pendingProviderError) Unwrap() error { return e.cause }

// PendingSettlement is carried by the exact failed call, avoiding a race with
// a different writer that reconciles between return and caller inspection.
func PendingSettlement(err error) *ProviderSettlement {
	var pending *pendingProviderError
	if errors.As(err, &pending) {
		return pending.settlement
	}
	return nil
}

// Reconcile neither repeats source IO nor adopts another command's outcome.
func (s *ProviderSettlement) Reconcile(ctx context.Context) (config.ProviderCommandReceipt, error) {
	if s == nil || s.authority == nil || s.pending == nil {
		return config.ProviderCommandReceipt{}, failure("provider_settlement_missing")
	}
	a := s.authority
	if err := a.take(ctx); err != nil {
		return config.ProviderCommandReceipt{}, err
	}
	defer a.release()
	if s.pending.settled {
		return s.pending.receipt, nil
	}
	if a.pendingProvider != s.pending {
		return config.ProviderCommandReceipt{}, failure("provider_settlement_owner")
	}
	receipt, err := a.reconcileProvider(ctx)
	if err == nil && !s.pending.settled {
		return receipt, failure("provider_publication_pending")
	}
	return receipt, err
}
