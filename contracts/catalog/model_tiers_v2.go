package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"sync"
)

//go:embed model-tiers.v2.json
var modelTiersV2JSON []byte

// ModelTierSource names model-tiers.v2.json in receipts and in the Auto reply.
const ModelTierSource = "catalog:model-tiers.v2"

// ModelTierRow is one declared model or family: Family is a canonical model
// name or a pattern of one (see model-tiers.v2.json) where * matches
// anything, Vendor its maker ("*" takes the host prefix or the route's
// vendor), Level 0-3, and Basis the ruling or vendor claim it comes from.
type ModelTierRow struct {
	Family string `json:"family"`
	Vendor string `json:"vendor"`
	Level  int    `json:"level"`
	Basis  string `json:"basis"`
	// CheckedAt is when a researched row's claim was read.
	CheckedAt string `json:"checked_at,omitempty"`
}

type modelTiersDoc struct {
	SchemaVersion string         `json:"schema_version"`
	Rows          []ModelTierRow `json:"rows"`
}

// ModelTierRows returns the declared rows in file order (internal/routing
// tier_match.go matches them). It fails only when the embedded map is invalid.
func ModelTierRows() ([]ModelTierRow, error) {
	rows, err := loadModelTiers()
	return append([]ModelTierRow(nil), rows...), err
}

// ModelTierVendors is every named maker in the map, in first-seen order.
func ModelTierVendors() []string {
	rows, _ := loadModelTiers()
	seen := map[string]bool{}
	var out []string
	for _, row := range rows {
		if row.Vendor != "*" && !seen[row.Vendor] {
			seen[row.Vendor] = true
			out = append(out, row.Vendor)
		}
	}
	return out
}

var loadModelTiers = sync.OnceValues(func() ([]ModelTierRow, error) {
	var doc modelTiersDoc
	if err := json.Unmarshal(modelTiersV2JSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode model-tiers.v2.json: %w", err)
	}
	if doc.SchemaVersion != "model-tiers.v2" {
		return nil, fmt.Errorf("catalog: model-tiers.v2.json has schema_version %q", doc.SchemaVersion)
	}
	for _, row := range doc.Rows {
		_, patternErr := path.Match(row.Family, "")
		switch {
		case row.Family == "" || row.Family != strings.ToLower(row.Family) || patternErr != nil || strings.ContainsAny(row.Family, "/:?[]"):
			return nil, fmt.Errorf("catalog: model-tiers.v2.json: family %q is not a lowercase pattern of letters, digits, -, . and *", row.Family)
		case row.Level < 0 || row.Level > 3:
			return nil, fmt.Errorf("catalog: model-tiers.v2.json: %s has level %d, not 0-3", row.Family, row.Level)
		case row.Vendor == "" || row.Basis == "":
			return nil, fmt.Errorf("catalog: model-tiers.v2.json: %s needs a vendor and a basis", row.Family)
		}
	}
	return doc.Rows, nil
})
