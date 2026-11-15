package bridge

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

type tierProjectionStore struct {
	seam.MessageStore
	conversation seam.Conversation
	err          error
}

func (s tierProjectionStore) LoadTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error) {
	return seam.Transcript{Conversation: s.conversation}, s.err
}
func TestComposerStandingAgentPermissionProjection(t *testing.T) {
	view := seam.ConfigView{Revision: 7, General: seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull,
		StandingAgentPermissionTiers: map[string]seam.PermissionTier{"agent:worker:main": seam.PermissionTierPlan}}}
	deps := Deps{Store: tierProjectionStore{conversation: seam.Conversation{ConversationID: "chat", StandingAgentID: "agent:worker:main"}}}
	got, err := composerPermissionTier(context.Background(), deps, view, "chat")
	expected, _ := seam.ResolveConfiguredPermissionTier(view.General, "chat", "agent:worker:main", seam.ConfigRevisionInt(7))
	if err != nil || got.Tier != expected.Tier || got.ConfigRevision.String() != expected.ConfigRevision.String() || got.Source != seam.PermissionTierSourceStandingAgent {
		t.Fatalf("projection %+v expected %+v error %v", got, expected, err)
	}
	for _, store := range []seam.MessageStore{nil, tierProjectionStore{}, tierProjectionStore{err: fmt.Errorf("unavailable")}} {
		if _, err := composerPermissionTier(context.Background(), Deps{Store: store}, view, "chat"); err == nil {
			t.Fatal("unavailable identity guessed a tier")
		}
	}
	got, err = composerPermissionTier(context.Background(), Deps{}, view, "")
	if err != nil || got.Tier != seam.PermissionTierFull || got.Source != seam.PermissionTierSourceAdminDefault {
		t.Fatalf("Admin projection %+v %v", got, err)
	}
	t.Log("Composer and admission share exact agent resolution; missing conversation identity refuses rather than guessing Admin Full.")
}
