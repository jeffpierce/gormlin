package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func configuredMessageCatalog(cfg config.Config) message.Catalog {
	catalog := make(message.Catalog, len(cfg.Bindings))
	for _, binding := range cfg.Bindings {
		catalog[binding.Coordinate.ModelBindingID] = binding.Coordinate
	}
	return catalog
}

func messageConfigRevisionReader(authority *config.Authority) func(context.Context) (seam.ConfigRevision, error) {
	return func(ctx context.Context) (seam.ConfigRevision, error) {
		snapshot, err := authority.Read(ctx)
		return seam.ConfigRevisionInt(int64(snapshot.Revision)), err
	}
}
