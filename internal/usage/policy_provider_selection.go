package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rule selection is validated against the configuration read at the admission
// revision; a conversation-qualified renewed runtime is validated against the
// configuration read at its actual provider revision. Both reads answer with the
// live configuration (SetPolicyConfigSource), so a limit saved mid-operation
// reaches the next decision.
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
