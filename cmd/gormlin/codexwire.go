package main

import (
	"encoding/json"
	provcodex "github.com/jeffpierce/gormlin/internal/provider/codex"
)

// Compatibility wrappers retained for host-local callers and package tests.
func translateTokenUsage(raw json.RawMessage) (json.RawMessage, bool) {
	return provcodex.NormalizeTokenUsage(raw)
}

func normalizeTokenCount(raw json.RawMessage) (json.RawMessage, bool) {
	return provcodex.NormalizeTokenCount(raw)
}

func remarshal(params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
