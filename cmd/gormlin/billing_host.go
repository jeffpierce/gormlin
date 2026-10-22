package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/billing"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() { ledger.Register(billing.Migration()) }

func newWindowBillingHost(ctx context.Context, db *ledger.Ledger, authority *config.Authority, log *slog.Logger) *billing.Host {
	return billing.NewHost(ctx, db, func(readCtx context.Context) ([]seam.BillingSourceConfig, error) {
		snapshot, err := authority.Read(readCtx)
		return snapshot.Config.BillingSources, err
	}, billing.Fetch, log)
}
