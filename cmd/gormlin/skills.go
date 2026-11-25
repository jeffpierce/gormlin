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
		// The catalog comes from the live settings: a save after the turn was
		// accepted (any setting) must not leave the turn without its skills.
		snapshot, err := authority.ReadCurrent(ctx, number, "skill_catalog")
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
