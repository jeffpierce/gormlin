package main

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/review"
)

// Migration 63 widens the review_proposals state CHECK for the revert states.
// It is registered from host composition, like migrations 43 and 45, and in its
// own file so the applied steps in migration_review.go are not touched.
func init() { ledger.Register(review.RevertStateMigration()) }
