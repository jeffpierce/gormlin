package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/review"
)

func init() { ledger.Register(review.Migration()); ledger.Register(review.ActionsMigration()) }
