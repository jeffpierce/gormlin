package main

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/teams"
)

func init() {
	ledger.Register(heartbeat.Migration())
	ledger.Register(heartbeat.RouteModelMigration())
	ledger.Register(conversation.WakeStopMigration())
	ledger.Register(teams.DeliveryMigration())
}
