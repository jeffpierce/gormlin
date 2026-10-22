package bridge

import (
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPalaceDatabaseCreateCommandReachesRealStore(t *testing.T) {
	store, err := palacestore.Open(t.Context(), t.TempDir(), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes: NewLanes(DefaultLaneConfig(), nil), PalaceDatabaseCreator: store}
	post := sendCommand(t, deps, SchemaPalaceDatabaseCreate,
		map[string]any{"command_id": "bridge-create-agents", "name": "agents", "description": "Agent sources"})
	receipt, ok := replyInner(t, post).(seam.PalaceDatabaseCreateReceipt)
	if !ok || receipt.Database.Name != "agents" || receipt.Replayed || receipt.CommandID != "bridge-create-agents" {
		t.Fatalf("bridge create reply = %+v (%T)", post.payload, replyInner(t, post))
	}
	items, _, err := store.Databases(t.Context())
	if err != nil || len(items) != 2 || items[0].Name != "agents" {
		t.Fatalf("command did not publish catalogued database: %+v, %v", items, err)
	}
	replay := sendCommand(t, deps, SchemaPalaceDatabaseCreate,
		map[string]any{"command_id": "bridge-create-agents", "name": "agents", "description": "Agent sources"})
	replayed, ok := replyInner(t, replay).(seam.PalaceDatabaseCreateReceipt)
	if !ok || !replayed.Replayed || replayed.SavedAt != receipt.SavedAt {
		t.Fatalf("bridge replay = %+v", replay.payload)
	}
}

func TestPalaceDatabaseCreateRefusesUnwiredAndWrongKind(t *testing.T) {
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes: NewLanes(DefaultLaneConfig(), nil)}
	post := sendCommand(t, deps, SchemaPalaceDatabaseCreate,
		map[string]any{"command_id": "bridge-create-agents", "name": "agents"})
	got := refusal(t, post)
	if got.Code != seam.CodeRouteUnavailable || got.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("unwired create = %+v", got)
	}
	if !KnownSchema(KindCommand, SchemaPalaceDatabaseCreate) || !KnownSchema(KindReply, SchemaPalaceDatabaseCreate) || KnownSchema(KindQuery, SchemaPalaceDatabaseCreate) {
		t.Fatal("database creation must be a command with a reply, never a query")
	}
}
