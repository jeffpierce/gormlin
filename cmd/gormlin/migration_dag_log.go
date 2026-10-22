package main

import (
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func init() { ledger.Register(dag.LogOutcomeMigration()) }
