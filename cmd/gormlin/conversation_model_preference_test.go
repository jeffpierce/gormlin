package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func electObserverModelPreference(t *testing.T, f *childRouteObserver, model string) {
	t.Helper()
	p, err := palace.Open(f.ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err = p.EnsureAgentsDatabase(f.ctx); err != nil {
		t.Fatal(err)
	}
	saved, err := p.MutateMemory(f.ctx, seam.PalaceMemoryMutation{
		CommandID: "preference-body", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: string(f.parent.StandingAgentID),
			Content: "name: Model preference observer\nenabled: true\nstanding: true\nmodel: " + model + "\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.config.ConfigureStandingAgentPalace(p, p)
	snapshot, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "preference-election", Source: "observer",
		ExpectedRevision: snapshot.Revision, Patch: seam.ConfigPatch{StandingAgent: &seam.StandingAgentEdit{
			StandingAgentID: f.parent.StandingAgentID,
			Election:        &seam.StandingAgentElection{Database: "agents", MemoryID: saved.Memory.ID, ExpectedUpdatedAt: saved.Memory.UpdatedAt}}}}); err != nil {
		t.Fatal(err)
	}
	current, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := f.config.ResolveStandingAgent(f.ctx, seam.ConfigRevisionInt(int64(current.Revision)), f.parent.StandingAgentID)
	if err != nil || definition == nil || definition.Model == nil || *definition.Model != model {
		t.Fatalf("Palace election did not retain the model preference: %+v %v", definition, err)
	}
}

func TestAgentModelPreferencePreservesChatRouteWithoutInventory(t *testing.T) {
	f := newChildRouteObserver(t)
	electObserverModelPreference(t, f, "new-model-not-listed")
	// Model the next fresh chat: there is a real prior Chat acceptance, but no
	// explicit model override owned by this conversation.
	tx, err := f.db.BeginWrite(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(f.ctx, `DELETE FROM conversation_model_choices WHERE conversation_id=?`, f.parent.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r := conversationModelPreferences{config: f.config, store: f.store}
	got, err := r.ConversationAgentPreference(f.ctx, f.origin.Endpoint, f.parent.ConversationID)
	want := f.parent.SelectedRouteModel.RouteModelIntent
	if err != nil || got == nil {
		t.Fatalf("unlisted model default was refused: %+v %v", got, err)
	}
	if got.AccountID != want.AccountID || got.RouteInstanceID != want.RouteInstanceID || got.RouteTypeID != want.RouteTypeID ||
		got.BillingLaneID != want.BillingLaneID || got.CredentialReference != want.CredentialReference || got.ExecutionMode != want.ExecutionMode ||
		got.VendorModelID != "new-model-not-listed" || got.ObservationID != "" {
		t.Fatalf("agent model default changed chat affinity or invented an observation: %+v", got)
	}
}

func TestSavedChatModelOutranksAgentPreference(t *testing.T) {
	f := newChildRouteObserver(t)
	electObserverModelPreference(t, f, "agent-model")
	selected := f.parent.SelectedRouteModel.RouteModelIntent
	selected.VendorModelID = "chat-model"
	if _, err := f.store.SetConversationModelChoice(f.ctx, seam.SetConversationModelChoiceCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "chat-model-choice", Endpoint: f.origin.Endpoint},
		ConversationID:     f.parent.ConversationID, AttachmentID: f.origin.AttachmentID,
		ExpectedAttachmentRevision: f.origin.AttachmentRevision, RouteModel: selected}); err != nil {
		t.Fatal(err)
	}
	r := conversationModelPreferences{config: f.config, store: f.store}
	preference, err := r.ConversationAgentPreference(f.ctx, f.origin.Endpoint, f.parent.ConversationID)
	if err != nil || preference != nil {
		t.Fatalf("explicit chat model was replaced by agent default: %+v %v", preference, err)
	}
	got, err := f.store.ReadConversationModelChoice(f.ctx, f.origin.Endpoint, f.parent.ConversationID, preference)
	if err != nil || got.Source != "saved" || got.RouteModel == nil || got.RouteModel.VendorModelID != "chat-model" {
		t.Fatalf("saved chat model lost its readback: %+v %v", got, err)
	}
}

func TestUnscopedAgentModelNeedsUniqueAccountRouteAndMode(t *testing.T) {
	f := newChildRouteObserver(t)
	snapshot, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := conversationModelPreferences{inventory: f.inventory}
	got, err := r.unscopedModelPreference(context.Background(), snapshot, "not-in-inventory")
	if err != nil || got == nil || got.VendorModelID != "not-in-inventory" {
		t.Fatalf("sole configured route required a listing: %+v %v", got, err)
	}
	second := snapshot.Config.Providers.Desired.Routes[0]
	second.ID = "second-route-with-no-listing"
	snapshot.Config.Providers.Desired.Routes = append(snapshot.Config.Providers.Desired.Routes, second)
	got, err = r.unscopedModelPreference(context.Background(), snapshot, "future-model")
	if err == nil || got != nil || err.Error() != "agent_preference_account_route_or_mode_ambiguous" {
		t.Fatalf("inventory chose a route without operator intent: %+v %v", got, err)
	}
}
