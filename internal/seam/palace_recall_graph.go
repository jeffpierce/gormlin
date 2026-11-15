package seam

import "encoding/json"

// PalaceRecallGraphBundle qualifies an expansion bundle by database.
type PalaceRecallGraphBundle struct {
	Database string          `json:"database"`
	Bundle   json.RawMessage `json:"bundle"`
}
