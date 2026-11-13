package providerhost

import (
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// One Ollama on this computer is one account. It serves the models it holds
// (RT-OLLAMA-LOCAL-PROXY, free) and, when it is signed in to an Ollama
// account, Ollama's cloud models through the same daemon
// (RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY, billed to that plan). The project lead, 2026-11-10:
// these were two accounts, so the same service had to be registered twice and
// its models were split between them. The two routes stay two routes, each
// with its own billing lane, so cloud use is still counted against the plan;
// they now sit on one account.

// joinsOllamaAccount reports whether an enrollment adds the other local-daemon
// route to an Ollama account that already exists: same account ID, same
// vendor, every route of that account is a local-daemon Ollama route on the
// very endpoint the request names, and none is of the requested type.
func joinsOllamaAccount(desired providerconfig.Desired, route enrollmentRoute, request seam.ProviderEnrollment) bool {
	if !route.local && !route.relay {
		return false
	}
	found := false
	for _, account := range desired.Accounts {
		if account.ID == request.AccountID {
			found = account.VendorID == route.descriptor.VendorID && account.Enabled
		}
	}
	if !found {
		return false
	}
	routes := 0
	for _, existing := range desired.Routes {
		if existing.AccountID != request.AccountID {
			continue
		}
		routes++
		localDaemon := existing.TypeID == providerconfig.RouteTypeOllamaLocalProxy || existing.TypeID == providerconfig.RouteTypeOllamaSubscriptionLocalRelay
		base, err := decodeHTTPBaseURL(existing.TypeID, existing.Settings)
		if !localDaemon || existing.TypeID == route.descriptor.ID || err != nil || base != request.BaseURL {
			return false
		}
	}
	return routes == 1
}
