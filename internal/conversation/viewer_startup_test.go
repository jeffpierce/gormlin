package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

func TestViewerStartupUsesCommittedDesktopTargetWithoutSettingsOrCatalogWriter(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	route, desktop, process := viewerStartupDesktop(t, s)
	saveViewerStartupTab(t, s, desktop, target.ConversationID)
	// Invalid window settings would fail a Settings.Read. The committed tab
	// remains available from the desktop authority while settings are unavailable.
	if err := s.homes.Files.WriteJSON(settingsfile.Override, map[string]int{sectionWindow: 7, modelDefaultSection: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetWindowConversationState(ctx, desktop, seam.WindowConversationStateCommand{}); err == nil {
		t.Fatal("save succeeded with invalid window settings")
	}

	var first, second seam.SurfaceEndpoint
	var a, b seam.ConversationMutation
	func() {
		hub.action.Lock()
		defer hub.action.Unlock()
		localFinish(t, func() error {
			var err error
			first, a, err = s.OpenViewerStartup(ctx, desktop)
			if err != nil {
				return err
			}
			second, b, err = s.OpenViewerStartup(ctx, desktop)
			return err
		})
	}()
	for _, opened := range []seam.ConversationMutation{a, b} {
		if opened.StandingRoute != route || opened.Conversation != target || opened.Attachment == nil ||
			opened.Attachment.ConversationID != target.ConversationID || opened.Attachment.Closed {
			t.Fatalf("wrong viewer startup scope: %+v", opened)
		}
	}
	if first.EndpointID == second.EndpointID || first.HostID == second.HostID || first.EndpointID == desktop.EndpointID ||
		first.HostID == desktop.HostID || a.Attachment.AttachmentID == b.Attachment.AttachmentID ||
		a.Attachment.EndpointID != first.EndpointID || b.Attachment.EndpointID != second.EndpointID {
		t.Fatal("viewer scopes were reused")
	}
	if got, ok, err := endpointProcess(ctx, second); err != nil || !ok || got != process {
		t.Fatal("viewer lacks exact host process evidence")
	}
	if err := s.CloseEndpoint(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, ok := liveAttachmentByID(b.Attachment.AttachmentID); !ok || got.Closed {
		t.Fatal("closing one viewer closed another viewer's attachment")
	}
	saveViewerStartupTab(t, s, second, route.Target.ConversationID)
	state, err := s.ReadWindowConversationState(ctx, second)
	if err != nil || state.ActiveConversationID == nil || *state.ActiveConversationID != route.Target.ConversationID {
		t.Fatalf("viewer lost its process-local navigation: %+v, %v", state, err)
	}
	_, after, err := s.OpenViewerStartup(ctx, desktop)
	if err != nil || after.Conversation != target {
		t.Fatalf("viewer navigation replaced the desktop target: %+v, %v", after.Conversation, err)
	}
}

func TestViewerStartupSkipsArchivedAndDeletedTabsAfterLateDesktopSaves(t *testing.T) {
	ctx := context.Background()
	s, archived, deleted := rehomeFixture(t)
	route, desktop, _ := viewerStartupDesktop(t, s)
	saveViewerStartupTab(t, s, desktop, archived.ConversationID)
	_, before, err := s.OpenViewerStartup(ctx, desktop)
	if err != nil || before.Conversation != archived || before.Attachment == nil {
		t.Fatalf("startup did not use the saved desktop tab: %+v, %v", before, err)
	}
	if _, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: archived.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if got, ok := liveAttachmentByID(before.Attachment.AttachmentID); !ok || !got.Closed {
		t.Fatal("archive left the viewer attachment open")
	}
	if _, err := s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: deleted.ConversationID}); err != nil {
		t.Fatal(err)
	}
	for _, removed := range []seam.OpaqueID{archived.ConversationID, deleted.ConversationID} {
		saveViewerStartupTab(t, s, desktop, removed)
		_, opened, err := s.OpenViewerStartup(ctx, desktop)
		if err != nil || opened.StandingRoute != route || opened.Conversation != route.Target {
			t.Fatalf("late save of %s escaped Main fallback: %+v, %v", removed, opened, err)
		}
	}
}

func viewerStartupDesktop(t *testing.T, s *Store) (seam.StandingRoute, seam.SurfaceEndpoint, seam.HostProcessIdentity) {
	t.Helper()
	ctx := context.Background()
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := s.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.CloseEndpoint(ctx, desktop); err != nil {
			t.Error(err)
		}
	})
	process := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "process"}
	if err := s.RegisterEndpointProcess(ctx, desktop, process); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BindPrimaryConversationWindow(ctx, desktop); err != nil {
		t.Fatal(err)
	}
	return route, desktop, process
}

func saveViewerStartupTab(t *testing.T, s *Store, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) {
	t.Helper()
	_, err := s.SetWindowConversationState(context.Background(), endpoint, seam.WindowConversationStateCommand{
		Tabs: []seam.WindowConversationTab{{ConversationID: id}}, ActiveConversationID: &id,
	})
	if err != nil {
		t.Fatal(err)
	}
}
