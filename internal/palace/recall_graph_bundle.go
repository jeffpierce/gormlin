package palace

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallGraphBundles keeps completeness, token accounting, omissions, and
// full path receipts with their source database. Packed bodies are subjects.
func recallGraphBundles(locals ...recallLocal) ([]seam.PalaceRecallGraphBundle, error) {
	var out []seam.PalaceRecallGraphBundle
	for _, local := range locals {
		if local.graphBundle == nil {
			continue
		}
		encoded, err := json.Marshal(local.graphBundle)
		if err != nil {
			return nil, err
		}
		out = append(out, seam.PalaceRecallGraphBundle{Database: local.database, Bundle: encoded})
	}
	return out, nil
}
