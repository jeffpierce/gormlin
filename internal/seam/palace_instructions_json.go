package seam

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Both slots are explicit on a replacement. Older callers omit the whole
// palace_sources field and retain existing sources through ConfigAuthority.
func (s *PalaceInstructionSources) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Persona json.RawMessage `json:"persona"`
		Role    json.RawMessage `json:"role"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if len(wire.Persona) == 0 || len(wire.Role) == 0 {
		return errors.New("palace_sources requires explicit persona and role references or null")
	}
	var out PalaceInstructionSources
	for _, item := range []struct {
		raw    json.RawMessage
		target **PalaceInstructionRef
	}{{wire.Persona, &out.Persona}, {wire.Role, &out.Role}} {
		if bytes.Equal(bytes.TrimSpace(item.raw), []byte("null")) {
			continue
		}
		var ref PalaceInstructionRef
		dec := json.NewDecoder(bytes.NewReader(item.raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ref); err != nil {
			return err
		}
		*item.target = &ref
	}
	*s = out
	return nil
}
