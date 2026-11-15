package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Existing control/reentry fixtures use the actual authenticated caller and
// configuration authority expected by the replay boundary.
func setupReplayControlFixture(t *testing.T, s *Store) seam.SurfaceEndpoint {
	t.Helper()
	ctx := context.Background()
	s.conversations = conversation.NewStore(s.homes, s.log)
	endpoint, err := s.conversations.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.conversations.CloseEndpoint(ctx, endpoint) })
	s.configuration = config.NewAuthority(config.Defaults(), s.log)
	return endpoint
}
