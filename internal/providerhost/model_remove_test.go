package providerhost

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
