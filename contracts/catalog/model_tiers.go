package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
)

//go:embed model-tiers.v1.json
var modelTiersJSON []byte

// ModelTierSource names model-tiers.v1.json in receipts and in the Auto row.
const ModelTierSource = "catalog:model-tiers.v1"

// ModelTier is one declared row: an exact model ID, its routing tier (quick,
// standard or deep) and the vendor statement it was read from.
type ModelTier struct {
	ID    string `json:"id"`
	Tier  string `json:"tier"`
	Basis string `json:"basis"`
}

type modelTiersDoc struct {
	SchemaVersion string      `json:"schema_version"`
	Models        []ModelTier `json:"models"`
}

// ModelTiers returns the declared rows in preference order (earlier rows of a
// tier are preferred). It fails only when the embedded table is invalid.
func ModelTiers() ([]ModelTier, error) {
	rows, err := loadModelTiers()
	return append([]ModelTier(nil), rows...), err
}

// ModelTierFor returns the declared row for one exact model ID.
func ModelTierFor(id string) (ModelTier, bool, error) {
	rows, err := loadModelTiers()
	for _, row := range rows {
		if row.ID == id {
			return row, true, err
		}
	}
	return ModelTier{}, false, err
}

var loadModelTiers = sync.OnceValues(func() ([]ModelTier, error) {
	var doc modelTiersDoc
	if err := json.Unmarshal(modelTiersJSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode model-tiers.v1.json: %w", err)
	}
	if doc.SchemaVersion != "model-tiers.v1" {
		return nil, fmt.Errorf("catalog: model-tiers.v1.json has schema_version %q", doc.SchemaVersion)
	}
	seen := map[string]bool{}
	for _, row := range doc.Models {
		switch {
		case row.ID == "" || seen[row.ID]:
			return nil, fmt.Errorf("catalog: model-tiers.v1.json has an empty or repeated id %q", row.ID)
		case row.Tier != "quick" && row.Tier != "standard" && row.Tier != "deep":
			return nil, fmt.Errorf("catalog: model-tiers.v1.json: %s has tier %q, not quick, standard or deep", row.ID, row.Tier)
		case row.Basis == "":
			return nil, fmt.Errorf("catalog: model-tiers.v1.json: %s has no basis", row.ID)
		}
		seen[row.ID] = true
	}
	return doc.Models, nil
})
