package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// An explicit Palace directory can be shared by otherwise independent profiles.
// Claim the actual store identity before opening its cached state. Nonblocking
// claims avoid deadlock for crossed profile/Palace selections.
func openOwnedPalace(ctx context.Context, cfg config.Config, rootOwner *singleinstance.Holder, log *slog.Logger) (*palacestore.Store, *singleinstance.Holder, error) {
	if !rootOwner.OwnsRoot(cfg.DataRoot) {
		return nil, nil, errors.New("Palace open requires the profile's live writer ownership")
	}
	root, err := singleinstance.ResolveRoot(cfg.MemoryDatabaseDirectory)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve Palace writer identity: %w", err)
	}
	owner, reused, err := rootOwner.HoldWriter(root, log)
	if err != nil {
		return nil, nil, fmt.Errorf("claim Palace writer: %w", err)
	}
	log.Info("Palace writer ownership selected", "module", "singleinstance", "receipt", true,
		"palace_root", root, "root_key", owner.Names().Key, "reused", reused,
		"release_owner", "boot_after_all_consumers_stop")
	store, err := palacestore.Open(ctx, root, cfg.MemoryDefaultDatabase, log)
	if err != nil {
		return nil, nil, fmt.Errorf("open private Palace store: %w", err)
	}
	return store, owner, nil
}
