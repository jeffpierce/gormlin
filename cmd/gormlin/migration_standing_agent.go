package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

func init() {
	ledger.Register(standingagent.Migration())
	ledger.Register(standingagent.PalaceInstructionMigration())
	ledger.Register(standingagent.SourceMigration())
}
