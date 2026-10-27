package standingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureSource returns the exact Palace instruction reference for one memory
// revision; an empty expectedUpdatedAt means the memory's current revision.
type CaptureSource func(ctx context.Context, database string, memoryID int64, expectedUpdatedAt string) (seam.PalaceInstructionRef, error)

type sourceInput struct {
	Database          string `json:"database"`
	MemoryID          int64  `json:"memory_id"`
	Digest            string `json:"digest"`
	ExpectedUpdatedAt string `json:"expected_updated_at"`
}

// captureShortSources lets an agent attach a persona or role by naming the
// Palace memory ({database, memory_id}). The host captures that exact
// revision and fills in the digest, which an agent has no way to compute
// (2026-10-27: the default agent saved its instructions to Palace, could not
// attach them, and went searching the disk). A full reference passes through.
func captureShortSources(ctx context.Context, capture CaptureSource, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return raw, nil // edit() reports the shape error
	}
	changed := false
	for _, layer := range []string{"persona", "role"} {
		value, ok := fields[layer]
		if !ok || string(bytes.TrimSpace(value)) == "null" {
			continue
		}
		var in sourceInput
		dec := json.NewDecoder(bytes.NewReader(value))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, fmt.Errorf("palace_sources.%s must be {\"database\", \"memory_id\"} or null", layer)
		}
		if in.Digest != "" {
			continue
		}
		if in.Database == "" || in.MemoryID < 1 {
			return nil, fmt.Errorf("palace_sources.%s needs the Palace database and a positive memory_id", layer)
		}
		if capture == nil {
			return nil, errors.New("Palace capture is unavailable, so a persona or role cannot be attached")
		}
		ref, err := capture(ctx, in.Database, in.MemoryID, in.ExpectedUpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("palace_sources.%s: Palace memory %s #%d could not be captured: %v", layer, in.Database, in.MemoryID, err)
		}
		encoded, err := json.Marshal(ref)
		if err != nil {
			return nil, err
		}
		fields[layer], changed = encoded, true
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(fields)
}
