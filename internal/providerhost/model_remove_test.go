package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRemoveModelFrozenRetryAndCommandKindCollision(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "commands.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `CREATE TABLE provider_model_commands (command_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, request_digest TEXT NOT NULL, command_json TEXT NOT NULL CHECK(length(command_json) <= 2097152), created_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	admin := &ModelAdmin{db: db}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host", Generation: 1}
	remove := seam.ProviderModelRemove{CommandID: "shared-id", ExpectedRevision: 7, TargetBinding: seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 3, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}, CredentialReferenceID: "credential", BillingLaneID: "lane"}
	removeCmd := frozenTestCommand(remove.CommandID, remove.ExpectedRevision, endpoint)
	digest := removeModelRequestDigest(remove, endpoint.PrincipalID)
	if _, err = admin.saveRemoveIntent(ctx, remove, endpoint.PrincipalID, digest, removeCmd); err != nil {
		t.Fatal(err)
	}
	replayed, found, err := admin.readRemoveIntent(ctx, remove, endpoint.PrincipalID, digest)
	if err != nil || !found || replayed.Config.Endpoint.EndpointID != endpoint.EndpointID {
		t.Fatalf("retry did not replay frozen intent: found=%v err=%v", found, err)
	}
	add := seam.ProviderModelAdd{CommandID: remove.CommandID, ExpectedRevision: 7, BaseBinding: remove.TargetBinding, CredentialReferenceID: "credential", BillingLaneID: "lane", ModelBindingID: "new", VendorModelID: "new-model", Label: "New", SelectionSource: "manual"}
	_, err = admin.saveModelIntent(ctx, add, endpoint.PrincipalID, modelRequestDigest(add, endpoint.PrincipalID), frozenTestCommand(add.CommandID, add.ExpectedRevision, endpoint))
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConfigConflict {
		t.Fatalf("add reused remove command ID without conflict: %v", err)
	}
}

func frozenTestCommand(id seam.OpaqueID, revision uint64, endpoint seam.SurfaceEndpoint) provideractivation.ProviderCommand {
	return provideractivation.ProviderCommand{Config: config.ProviderCommand{CommandID: id, ExpectedRevision: revision, Source: "gui", Endpoint: &endpoint,
		Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}}}
}

func TestRemoveModelRefusalAndLastEnabledRouteBinding(t *testing.T) {
	id := "target"
	desired := providerconfig.Desired{Defaults: providerconfig.Defaults{Conversation: &providerconfig.Selection{BindingID: id}}, Bindings: []providerconfig.Binding{{ID: id, RouteID: "route", Enabled: true}}}
	if err := (&ModelAdmin{}).refuseReferencedRemoval(context.Background(), config.Snapshot{}, desired, seam.OpaqueID(id)); err == nil {
		t.Fatal("conversation default removal was accepted")
	}
	desired.Defaults.Conversation = nil
	desired.Fallbacks = []providerconfig.FallbackPolicy{{ID: "policy", From: providerconfig.Selection{BindingID: id}}}
	if err := (&ModelAdmin{}).refuseReferencedRemoval(context.Background(), config.Snapshot{}, desired, seam.OpaqueID(id)); err == nil {
		t.Fatal("fallback source removal was accepted")
	}
	if removeLastEnabledBindingAllowed(desired, id) {
		t.Fatal("last enabled route binding removal was accepted")
	}
	desired.Bindings = append(desired.Bindings, providerconfig.Binding{ID: "other", RouteID: "route", Enabled: true})
	if !removeLastEnabledBindingAllowed(desired, id) {
		t.Fatal("removal with another enabled route binding was refused")
	}
}
