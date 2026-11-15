package config

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGReplaySettingsApplyAndFileRoundTrip(t *testing.T) {
	cfg := Defaults()
	if cfg.DAGReplayTotalBytes != 256<<20 || cfg.DAGReplayMaxRecords != 4096 || cfg.DAGReplayPerRunBytes != 32<<20 {
		t.Fatalf("wrong replay defaults: %+v", generalSettings(cfg))
	}
	total, count, perRun := int64(512<<20), 8192, int64(64<<20)
	updated, err := applyPatch(cfg, seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{
		DAGReplayTotalBytes: &total, DAGReplayMaxRecords: &count, DAGReplayPerRunBytes: &perRun,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	view := generalSettings(updated)
	if view.DAGReplayTotalBytes != total || view.DAGReplayMaxRecords != count || view.DAGReplayPerRunBytes != perRun {
		t.Fatalf("live view does not reflect applied limits: %+v", view)
	}
	raw, _ := json.Marshal(int64(1024 << 20))
	fromFile, _, err := applyOneFileValue(updated, seam.ConfigFileValue{Key: "dagReplayTotalBytes", Value: raw})
	if err != nil || fromFile.DAGReplayTotalBytes != 1024<<20 || fromFile.DAGReplayMaxRecords != count {
		t.Fatalf("file update changed unrelated limit or failed: %+v %v", fromFile, err)
	}
	legacy := cfg
	legacy.DAGReplayTotalBytes, legacy.DAGReplayMaxRecords, legacy.DAGReplayPerRunBytes = 0, 0, 0
	legacy, err = validateSnapshot(legacy)
	if err != nil || legacy.DAGReplayTotalBytes != 256<<20 || legacy.DAGReplayMaxRecords != 4096 || legacy.DAGReplayPerRunBytes != 32<<20 {
		t.Fatalf("legacy settings lost defaults: %+v %v", legacy, err)
	}
}

func TestDAGReplaySettingsRejectInvalidWithoutChangingSaved(t *testing.T) {
	base := Defaults()
	zero, tooMany, tooLarge := int64(0), MaxDAGReplayMaxRecords+1, MaxDAGReplayPerRunBytes+1
	for _, p := range []seam.GeneralPatch{{DAGReplayTotalBytes: &zero}, {DAGReplayMaxRecords: &tooMany}, {DAGReplayPerRunBytes: &tooLarge}} {
		if _, err := applyPatch(base, seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{General: &p}}); err == nil {
			t.Fatalf("invalid limit accepted: %+v", p)
		}
	}
	if base.DAGReplayTotalBytes != 256<<20 || base.DAGReplayMaxRecords != 4096 || base.DAGReplayPerRunBytes != 32<<20 {
		t.Fatal("refused patch mutated prior settings")
	}
}
