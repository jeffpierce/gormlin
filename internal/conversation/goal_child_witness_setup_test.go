package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// GoalChildWitnessSetup installs the test host's temporary conversation home
// and an endpoint with the same principal the work producer will read.
func GoalChildWitnessSetup(t *testing.T) (*Store, *homes.Homes, seam.ConversationCoordinate, seam.SurfaceEndpoint) {
	t.Helper()
	s, parent, _ := rehomeFixture(t)
	old := hub.standingAuthority()
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	t.Cleanup(func() { hub.setAuthority(old) })
	principal, err := processPrincipal()
	if err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: principal}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint}
	live.mu.Unlock()
	t.Cleanup(func() { live.mu.Lock(); delete(live.endpoints, endpoint.EndpointID); live.mu.Unlock() })
	return s, s.homes, parent, endpoint
}

func GoalChildWitnessAttach(t *testing.T, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) seam.AttachmentCoordinate {
	t.Helper()
	attachment, err := openAttachment(context.Background(), endpoint, id)
	if err != nil {
		t.Fatal(err)
	}
	return seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: id}
}
