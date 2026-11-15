package dag

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedRunCanonicalIdentityAndHostAttachment(t *testing.T) {
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	stamp := parseTime(run.CreatedAt)
	job := jobfiles.Job{ID: "run", Kind: kindDAG, State: jobfiles.StateRunning, CreatedAt: stamp, UpdatedAt: stamp, Body: body}
	if err = retainedRunMatches(job, run); err != nil {
		t.Fatalf("canonical run refused: %v", err)
	}
	duplicate := job
	duplicate.Body = append(append([]byte(nil), body[:len(body)-1]...), []byte(`,"run_id":"run"}`)...)
	if err = retainedRunMatches(duplicate, run); err == nil {
		t.Fatal("duplicate retained fields were accepted")
	}
	altered := job
	altered.Cause = "operator changed the envelope"
	if err = retainedRunMatches(altered, run); err == nil {
		t.Fatal("changed retained envelope was accepted")
	}
	var decoded runDoc
	if err = json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if run.Definition != nil || string(decoded.Definition) != "null" {
		t.Fatalf("fixture does not exhibit nil RawMessage roundtrip: %q / %q", run.Definition, decoded.Definition)
	}
	changed := *run
	changed.Principal = "other"
	if err = retainedRunMatches(job, &changed); err == nil {
		t.Fatal("different saved producer identity was accepted")
	}
	hostOnly := *run
	hostOnly.Tasks = []*taskDoc{{ID: "task", Attempts: []*attemptDoc{{ID: "attempt", AdmissionPending: &seam.ChildCreateCommand{OriginalAttachment: &seam.AttachmentCoordinate{AttachmentID: "live"}}}}}}
	job.Body, err = json.Marshal(&hostOnly)
	if err != nil {
		t.Fatal(err)
	}
	if err = retainedRunMatches(job, &hostOnly); err == nil {
		t.Fatal("host-only child attachment was silently collapsed")
	}
	hostOnly.Tasks[0].Attempts[0].AdmissionPending.OriginalAttachment = nil
	hostOnly.Tasks[0].Attempts[0].AdmissionPending.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "fixture", HostPromptMetadata: true}}}
	job.Body, err = json.Marshal(&hostOnly)
	if err != nil {
		t.Fatal(err)
	}
	if err = retainedRunMatches(job, &hostOnly); err == nil {
		t.Fatal("host-only content metadata was silently collapsed")
	}
}
