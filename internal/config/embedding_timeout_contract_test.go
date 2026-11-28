package config

// Senior re-review of 3707bd181, low and still open: Admin accepted
// memory_embedding_timeout values the embedder cannot represent, so the save
// read as successful and every later embedding failed as invalid config.
//
// The save door and the embedder now share seam.PalaceEmbeddingTimeout. This
// pins the boundary at the Admin save door and the stored-config migration that
// keeps a value written before the rule from bricking startup.
//
// Package-level proof only; the live witness is an Admin save refusal (see the
// task report).

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmbeddingTimeoutSaveDoorSharesTheEmbedderContract(t *testing.T) {
	limit := int(seam.MaxPalaceEmbeddingTimeoutSeconds)
	saved, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{
		General: &seam.GeneralPatch{MemoryEmbeddingTimeout: &limit}}})
	if err != nil || saved.MemoryEmbeddingTimeout != limit {
		t.Fatalf("largest representable timeout = (%d, %v), want it saved", saved.MemoryEmbeddingTimeout, err)
	}
	tooLarge := limit + 1
	_, err = applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{
		General: &seam.GeneralPatch{MemoryEmbeddingTimeout: &tooLarge}}})
	if err == nil || !strings.Contains(err.Error(), "MemoryEmbeddingTimeout") {
		t.Fatalf("unrepresentable timeout save error = %v, want the save refused and naming MemoryEmbeddingTimeout", err)
	}
}

func TestStoredEmbeddingTimeoutBeyondTheContractIsClampedOnRead(t *testing.T) {
	limit := int(seam.MaxPalaceEmbeddingTimeoutSeconds)
	stale := Defaults()
	stale.MemoryEmbeddingTimeout = limit + 1
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	loaded, _, _, clamp, err := decodeStoredConfig(raw)
	if err != nil {
		t.Fatalf("stored config with an unrepresentable timeout = %v, want it migrated, not refused", err)
	}
	if clamp == nil || clamp.Stored != limit+1 || clamp.Effective != limit || loaded.MemoryEmbeddingTimeout != limit {
		t.Fatalf("clamp = %+v, loaded timeout = %d; want stored %d clamped to %d", clamp, loaded.MemoryEmbeddingTimeout, limit+1, limit)
	}
}
