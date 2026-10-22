package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/runartifacts"
)

func init() {
	ledger.Register(runartifacts.Migration())
	ledger.Register(review.RunSetMigration())
}
