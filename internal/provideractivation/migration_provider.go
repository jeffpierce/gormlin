package provideractivation

import (
	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	_ "github.com/jeffpierce/gormlin/internal/providergeneration"
)

func init() {
	ledger.Register(config.ProviderCommandMigration())
}
