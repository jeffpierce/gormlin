package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rule selection still uses the original accepted snapshot. Only validation of
// a conversation-qualified renewed runtime uses its actual provider revision.
func (s *Store) validatePolicyAttemptSelection(ctx context.Context, original config.Config,
	a seam.UsageAttribution, auth *seam.PolicyAdmissionAuthorization) error {
	if auth == nil || auth.Provider == nil {
		return config.ValidateUsageBinding(original, a)
	}
	revision, err := revisionNumber(auth.Provider.ConfigurationRevision)
	if err != nil {
		return err
	}
	actual, err := s.policyConfigAt(ctx, revision)
	if err != nil {
		return err
	}
	validation := a
	validation.ConfigRevision = auth.Provider.ConfigurationRevision
	validation.RequestedBinding = a.SelectedBinding
	return config.ValidateUsageBinding(actual.Config, validation)
}
