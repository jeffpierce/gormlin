package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLegacyWholeFileDigestKeepsSavedValueAndRecordsBaseline(t *testing.T) {
	value, _ := json.Marshal("warn")
	hash := sha256.Sum256(value)
	input := seam.ConfigFileInput{Digest: "same-file", Fields: []seam.ConfigFileValue{{
		Key: "LoggingLevel", Value: value, Hash: hex.EncodeToString(hash[:]),
	}}}
	base := Defaults()
	base.LoggingLevel = "debug" // a later Admin edit from a pre-key-hash snapshot
	base.BootstrapFileDigest = input.Digest

	got, skipped, _, err := applyBootstrapFileInput(base, &input, false)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("apply: skipped=%v err=%v", skipped, err)
	}
	if got.LoggingLevel != "debug" {
		t.Fatalf("unchanged file reasserted %q over the saved Admin value", got.LoggingLevel)
	}
	if got.BootstrapFileLayer["LoggingLevel"] != input.Fields[0].Hash {
		t.Fatalf("unchanged legacy file did not record its per-key baseline: %v", got.BootstrapFileLayer)
	}
	if BootstrapFileInputNeedsApply(got, &input) {
		t.Fatal("unchanged legacy file still needs apply after its baseline was recorded")
	}
}

func TestLiveFileLocationChangeIsHandledWithoutRetargetingAuthority(t *testing.T) {
	value, _ := json.Marshal(`C:\new-root`)
	hash := sha256.Sum256(value)
	input := seam.ConfigFileInput{Digest: "changed-location", Fields: []seam.ConfigFileValue{{
		Key: "DataRoot", Value: value, Hash: hex.EncodeToString(hash[:]),
	}}}
	base := Defaults().WithDataRoot(`C:\current-root`)
	got, issues, _, err := applyBootstrapFileInput(base, &input, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.DataRoot != base.DataRoot || got.BootstrapFileDigest != input.Digest {
		t.Fatalf("live location edit retargeted authority or was not handled: root=%q digest=%q", got.DataRoot, got.BootstrapFileDigest)
	}
	if len(issues) != 1 || issues[0].Field != "DataRoot" || issues[0].Cause != "location_change_requires_bootstrap_relocation" {
		t.Fatalf("location edit issue=%+v", issues)
	}
}
