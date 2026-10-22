package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/teams"
)

func init() {
	ledger.Register(teams.Migration())
	ledger.Register(teams.ActivityMigration())
	ledger.Register(teams.ChannelsMigration())
}
