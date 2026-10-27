package usage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
)

// SetPolicyConfigSource installs how a policy decision reads the accepted
// configuration of the revision a request was admitted under. Configuration
// revision history no longer exists, so the host supplies the settings the
// request was accepted with (the current accepted snapshot).
func (s *Store) SetPolicyConfigSource(read func(ctx context.Context, revision uint64) (config.Snapshot, error)) {
	s.policyConfig = read
}

// policyConfigAt reads the accepted configuration for a revision. It fails
// naming the missing source rather than guessing a default.
func (s *Store) policyConfigAt(ctx context.Context, revision uint64) (config.Snapshot, error) {
	if s.policyConfig == nil {
		return config.Snapshot{}, fmt.Errorf("%w: usage has no policy config source (join need: host calls usage.Store.SetPolicyConfigSource with the config authority's current accepted snapshot)", errPolicyConfigSource)
	}
	return s.policyConfig(ctx, revision)
}

var errPolicyConfigSource = errors.New("policy config source missing")
