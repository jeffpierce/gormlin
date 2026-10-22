package bridge

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func TestStartupStatusIsObservationOnlyEvent(t *testing.T) {
	page := &startupPage{}
	gate := AttachStartup(page, StartupDeps{})
	status := seam.StartupStatus{StartupID: "startup", Phase: "starting", Stage: "providers", Cause: "source_missing", Attempt: 2}
	if err := gate.PostState(status); err != nil {
		t.Fatal(err)
	}
	post := page.snapshot()[0]
	data, err := json.Marshal(post.payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Schema  string             `json:"schema_version"`
		Payload seam.StartupStatus `json:"payload"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if post.kind != "event" || decoded.Schema != seam.SchemaStartupStatus || decoded.Payload != status {
		t.Fatalf("status wire changed: %s", data)
	}
	if KnownSchema(KindQuery, "gormlin.startup.read.v1") || KnownSchema(KindCommand, "gormlin.startup.repair.v1") {
		t.Fatal("retired startup repair schemas were restored")
	}
}
