package tools

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PalaceDatabaseCatalog is the live catalog authority, not a copied boot default.
type PalaceDatabaseCatalog interface {
	Databases(context.Context) ([]seam.PalaceDatabase, string, error)
}

type palaceDefaultKey struct{}
type palaceDefault struct{ database string }

func (r *Registry) SetPalaceDatabaseCatalog(catalog PalaceDatabaseCatalog) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.palaceCatalog = catalog
}

// Capture once before any gate. Nested consolidated dispatch retains this exact
// target even if a live configuration edit changes the default while waiting.
// Plural scopes, bootstrap roles and crosslink pairs never acquire a default.
func (r *Registry) capturePalaceDatabase(ctx context.Context, family string, args map[string]any) (context.Context, error) {
	switch family {
	case "palace_memory", "palace_graph", "palace_semantic", "palace_index", "palace_maintenance", "palace_recall", "palace_similarity":
	default:
		return ctx, nil
	}
	if action, _ := args["action"].(string); family == "palace_recall" && action != "single" {
		return ctx, nil
	}
	if _, captured := ctx.Value(palaceDefaultKey{}).(palaceDefault); captured {
		return ctx, nil
	}
	if explicit, _ := args["database"].(string); explicit != "" || PersonalPalaceDatabase(ctx) != "" {
		return ctx, nil
	}
	r.mu.RLock()
	catalog := r.palaceCatalog
	r.mu.RUnlock()
	if catalog == nil {
		return ctx, nil
	}
	_, database, err := catalog.Databases(ctx)
	if err != nil {
		return ctx, fmt.Errorf("ERR-ROUTE-UNAVAILABLE: Palace default database catalog could not be read: %w", err)
	}
	return context.WithValue(ctx, palaceDefaultKey{}, palaceDefault{database}), nil
}
