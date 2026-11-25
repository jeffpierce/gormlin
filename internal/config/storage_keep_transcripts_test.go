package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The run evidence prune is on unless the person turns it off: the default, and any settings saved before the
// field existed, leave KeepSupersededRunTranscripts false. Changing it is named like any other setting.
func TestKeepSupersededRunTranscriptsDefaultsToPruning(t *testing.T) {
	if DefaultStorageSettings().KeepSupersededRunTranscripts {
		t.Fatal("the prune must be on by default")
	}
	before, after := DefaultStorageSettings(), DefaultStorageSettings()
	after.KeepSupersededRunTranscripts = true
	changed := storageChanged(before, after)
	if len(changed) != 1 || changed[0] != "keep_superseded_run_transcripts" {
		t.Fatalf("changed = %v", changed)
	}
	if got := storageChanges(before, after, changed); len(got) != 1 || got[0] != "keep_superseded_run_transcripts false->true" {
		t.Fatalf("changes = %v", got)
	}
	if problems := ValidateStorageSettings(after); len(problems) != 0 {
		t.Fatalf("problems %+v", problems)
	}
	var _ seam.StorageSettings = after
}
