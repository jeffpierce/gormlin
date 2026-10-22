package providerhost

import (
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preparation failures belong to the credential reference's routes; unrelated
// references keep their activation plans. The desired graph remains unchanged.
func activationPlansIsolated(d providerconfig.Desired, metadata []credentialauthority.ActivationMetadata, command seam.OpaqueID, active map[string]bool, excluded map[string]providerruntime.RouteUnavailable) ([]credentialauthority.ActivationPlan, map[string]int64, []credentialauthority.SubjectPinIntent, error) {
	var plans []credentialauthority.ActivationPlan
	grants := map[string]int64{}
	intents := map[string]credentialauthority.SubjectPinIntent{}
	for _, ref := range d.Credentials {
		one := d
		one.Credentials = []providerconfig.CredentialReference{ref}
		prepared, revisions, pins, err := activationPlans(one, nil, metadata, command, false, active)
		if err != nil {
			for _, route := range d.Routes {
				if route.CredentialID == ref.ID && route.Enabled {
					if _, recorded := excluded[route.ID]; !recorded {
						excluded[route.ID] = provideractivation.UnavailableRoute(route, "credential_metadata", err, command, 0)
					}
				}
			}
			continue
		}
		plans = append(plans, prepared...)
		for id, revision := range revisions {
			grants[id] = revision
		}
		for _, pin := range pins {
			intents[pin.AccountID+"\x00"+string(pin.Namespace)] = pin
		}
	}
	out := make([]credentialauthority.SubjectPinIntent, 0, len(intents))
	for _, pin := range intents {
		out = append(out, pin)
	}
	return plans, grants, out, nil
}
