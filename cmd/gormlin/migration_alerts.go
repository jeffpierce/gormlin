package main

import (
	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func init() { ledger.Register(alerts.Migration()); ledger.Register(alerts.DeliveryMigration()) }
