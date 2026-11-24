package bridge

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type effortProjectionPreferences struct {
	seam.ConversationAgentPreferenceReader
	seam.ConversationEffortDefaultsReader
	route              *seam.RouteModelIntent
	effort             string
	adminThinkingLevel string
}

func (p effortProjectionPreferences) ConversationAgentPreference(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (*seam.RouteModelIntent, error) {
	return p.route, nil
}
func (p effortProjectionPreferences) ConversationEffortDefaults(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (string, string, string, error) {
	return p.effort, "", p.adminThinkingLevel, nil
}

type effortProjectionStore struct {
	seam.ConversationCatalogStore
	conversation seam.OpaqueID
	global       seam.RouteModelIntent
	effort       string
	savedRoutes  int
}

func (s *effortProjectionStore) ReadConversationModelChoice(_ context.Context, _ seam.SurfaceEndpoint, id seam.OpaqueID, agent *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	choice := seam.ConversationModelChoice{ConversationID: id, Effort: s.effort, EffortOverride: s.effort, Revision: 2}
	if agent != nil {
		choice.RouteModel, choice.Source = agent, "agent_preference"
	} else {
		choice.RouteModel, choice.Source = &s.global, "global_default"
	}
	return choice, nil
}
func (s *effortProjectionStore) SetConversationModelChoice(context.Context, seam.SetConversationModelChoiceCommand) (seam.ConversationModelChoice, error) {
	s.savedRoutes++
	return seam.ConversationModelChoice{}, nil
}
func (s *effortProjectionStore) ReadConversationEffortOverride(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (string, error) {
	return s.effort, nil
}
func (s *effortProjectionStore) SetConversationModelEffort(_ context.Context, cmd seam.SetConversationModelEffortCommand) (seam.ConversationModelChoice, error) {
	s.effort = cmd.Effort
	return seam.ConversationModelChoice{ConversationID: cmd.ConversationID, Effort: cmd.Effort,
		EffortOverride: cmd.Effort, Source: "none"}, nil
}

func TestEffortMutationReplyKeepsInheritedAgentOrGlobalModel(t *testing.T) {
	for _, source := range []string{"agent_preference", "global_default"} {
		t.Run(source, func(t *testing.T) {
			ctx := context.Background()
			id := seam.OpaqueID("conversation")
			global := seam.RouteModelIntent{VendorModelID: "global-model"}
			prefs := effortProjectionPreferences{adminThinkingLevel: "low"}
			if source == "agent_preference" {
				prefs.route = &seam.RouteModelIntent{VendorModelID: "agent-model"}
				prefs.effort = "high"
			}
			store := &effortProjectionStore{conversation: id, global: global}
			_, err := store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{ConversationID: id, Effort: "provider_default"})
			if err != nil {
				t.Fatal(err)
			}
			endpoint := seam.SurfaceEndpoint{}
			deps := Deps{Endpoint: &endpoint, ConversationPreferences: prefs}
			got, err := readEffectiveConversationChoice(ctx, deps, store, id, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			wantModel, wantInherited, wantInheritedSource := "global-model", "low", "admin"
			if source == "agent_preference" {
				wantModel, wantInherited, wantInheritedSource = "agent-model", "high", "agent"
			}
			if string(got.Source) != source || got.RouteModel == nil || got.RouteModel.VendorModelID != wantModel ||
				got.EffortOverride != "provider_default" || got.Effort != "provider_default" || got.EffortSource != "chat" ||
				got.InheritedEffort != wantInherited || string(got.InheritedEffortSource) != wantInheritedSource {
				t.Fatalf("effort reply lost inherited model or override: %#v", got)
			}
			if store.savedRoutes != 0 {
				t.Fatalf("readback persisted an inherited route as explicit: %d writes", store.savedRoutes)
			}
		})
	}
}
