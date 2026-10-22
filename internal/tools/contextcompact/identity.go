package contextcompact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type digestSource struct {
	SessionSummary string                     `json:"session_summary"`
	Handoff        string                     `json:"handoff"`
	Profile        string                     `json:"profile,omitempty"`
	Scope          *seam.PalaceBootstrapScope `json:"scope,omitempty"`
}

func digest(v digestSource) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func commandID(operation seam.OpaqueID, callID string) seam.OpaqueID {
	raw, _ := json.Marshal([]string{"gormlin.context_compact.command.v1", string(operation), callID})
	sum := sha256.Sum256(raw)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}
