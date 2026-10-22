package main

import (
	"context"
	"path/filepath"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/skills"
)

func skillCatalogReader(authority *config.Authority) func(context.Context, seam.ConfigRevision) (*seam.SkillCatalog, error) {
	return func(ctx context.Context, revision seam.ConfigRevision) (*seam.SkillCatalog, error) {
		number, err := strconv.ParseUint(revision.String(), 10, 64)
		if err != nil {
			return nil, err
		}
		snapshot, err := authority.ReadRevision(ctx, number)
		if err != nil {
			return nil, err
		}
		directories := config.EffectiveSkillDirectories(snapshot.Config)
		for index, directory := range directories {
			if !filepath.IsAbs(directory) {
				directories[index] = filepath.Join(snapshot.Config.DataRoot, directory)
			}
		}
		catalog, err := skills.Scan(ctx, directories)
		return &catalog, err
	}
}
