package providerhost

import "github.com/jeffpierce/gormlin/internal/providerconfig"

func (r *routeRecovery) currentRecoveryRoutes() []providerconfig.Route {
	if r == nil || r.authority == nil {
		return nil
	}
	snapshot, err := r.authority.Read(r.ctx)
	if err != nil || snapshot.Config.Providers == nil {
		return nil
	}
	return snapshot.Config.Providers.Desired.Routes
}
