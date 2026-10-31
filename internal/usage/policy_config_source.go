package usage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
)

// SetPolicyConfigSource installs how a policy decision reads the accepted
// configuration of the revision a request was admitted under. Only the live
// revision exists; the host's source returns it and fails, naming both
// revisions, for any other. The host calls this once, right after NewStore,
// before the store is shared.
func (s *Store) SetPolicyConfigSource(read func(ctx context.Context, revision uint64) (config.Snapshot, error)) {
	s.policyConfig = read
	s.seedAnnounced(context.Background())
}

// policyConfigAt reads the accepted configuration for a revision. It fails
// naming the missing source rather than guessing a default.
func (s *Store) policyConfigAt(ctx context.Context, revision uint64) (config.Snapshot, error) {
	if s.policyConfig == nil {
		return config.Snapshot{}, fmt.Errorf("%w: the host composed this usage store without SetPolicyConfigSource", errPolicyConfigSource)
	}
	return s.policyConfig(ctx, revision)
}

var errPolicyConfigSource = errors.New("usage policy config source missing")
