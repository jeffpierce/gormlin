package standingagent

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodeRef(raw json.RawMessage) (*seam.PalaceInstructionRef, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	var ref seam.PalaceInstructionRef
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ref); err != nil {
		return nil, errors.New("invalid Palace instruction reference")
	}
	return &ref, nil
}
