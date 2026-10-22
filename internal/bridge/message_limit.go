package bridge

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rawMessageLimit keeps ordinary commands bounded while allowing the operator
// to edit a retained Browser answer without changing its native content limit.
// Large input is hard-capped before the header scan; the scan never materializes
// the payload. Decode and the route still validate the complete request.
func rawMessageLimit(kind string, raw json.RawMessage) int {
	if len(raw) <= MaxRawMessageBytes || kind != string(KindCommand) || len(raw) > seam.PalaceMemoryMaxJSONBytes {
		return MaxRawMessageBytes
	}
	var header struct {
		SchemaVersion string `json:"schema_version"`
	}
	if json.Unmarshal(raw, &header) == nil && header.SchemaVersion == SchemaPalaceMemoryMutate {
		return seam.PalaceMemoryMaxJSONBytes
	}
	return MaxRawMessageBytes
}
