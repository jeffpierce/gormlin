package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerhost"
)

func init() {
	ledger.Register(modeldiscovery.Migration())
	ledger.Register(modeldiscovery.RouteMigration())
	ledger.Register(providerhost.ModelCommandMigration())
	ledger.Register(providerhost.EnrollmentCommandMigration())
}
