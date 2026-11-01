package runartifacts

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type keptSources struct {
	unavailableSources
	kept []json.RawMessage
}

func (k *keptSources) Publications(context.Context, seam.OpaqueID) ([]json.RawMessage, error) {
	return k.kept, nil
}

// A publication kept in the run's job body is read back by a Store whose
// in-process memory has never seen it (the state after a restart).
func TestPublicationsSurviveEmptyMemory(t *testing.T) {
	rec := publicationRecord{ID: "pub1", Run: "run1", Task: "t1", Attempt: "a1", Created: time.Now().UTC(),
		Versions: []versionRecord{{ID: "v1", Intent: "workspace", Repository: "/r", Path: "a.txt", Digest: "d"}}}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{mem: newMemory(), sources: &keptSources{kept: []json.RawMessage{raw}}, log: slog.Default()}
	got, ok, err := s.publishedVersion(context.Background(), "run1", "v1")
	if err != nil || !ok || got.Path != "a.txt" || got.Digest != "d" {
		t.Fatalf("version = %+v ok=%v err=%v", got, ok, err)
	}
}
