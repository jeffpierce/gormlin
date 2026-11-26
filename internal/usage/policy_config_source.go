package usage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
)

// SetPolicyConfigSource installs how a policy decision reads configuration for
// the revision the caller names: the admission revision, or the provider's
// configuration revision when validating a provider selection. Only the live
// revision is read; the source answers with the live configuration whatever
// revision was asked for, so a limit saved mid-operation applies to the next
// decision. The host calls this once, right after NewStore, before the store is
// shared.
func (s *Store) SetPolicyConfigSource(read func(ctx context.Context, revision uint64) (config.Snapshot, error)) {
	s.policyConfig = read
}

// policyConfigAt reads the configuration for the revision the caller names. It
// fails naming the missing source rather than guessing a default. The revision
// says which configuration the caller means to use, not which one is returned:
// the host source answers with the live configuration (SetPolicyConfigSource).
func (s *Store) policyConfigAt(ctx context.Context, revision uint64) (config.Snapshot, error) {
	if s.policyConfig == nil {
		return config.Snapshot{}, fmt.Errorf("%w: the host composed this usage store without SetPolicyConfigSource", errPolicyConfigSource)
	}
	return s.policyConfig(ctx, revision)
}

var errPolicyConfigSource = errors.New("usage policy config source missing")
