package conversation

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingCaptureAttemptRejectsProjectionConflicts(t *testing.T) {
	producer, command, observation, expected, attempted := pendingCaptureFixture("qualification")
	rec := childOriginRecord{Admission: seamChildAdmissionForPending(observation), Results: []seam.ChildResultObservation{observation}}
	body, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	attempted.Body = body
	snapshot := pendingCaptureSnapshot{Command: command, Producer: producer, Observation: observation, Expected: expected, Attempted: attempted}
	if err = qualifyPendingCaptureAttempt(snapshot); err != nil {
		t.Fatal(err)
	}
	changed := snapshot
	changed.Observation.ReceiptID = "different"
	if err = qualifyPendingCaptureAttempt(changed); err == nil {
		t.Fatal("altered observation accepted")
	}
	st := &childState{results: map[seam.OpaqueID]seam.ChildResultObservation{}}
	if err = validatePendingCaptureProjection(st, snapshot); err != nil {
		t.Fatal(err)
	}
	conflicting := observation
	conflicting.ReceiptID = "other"
	st.results[observation.ResultID] = conflicting
	if err = validatePendingCaptureProjection(st, snapshot); err == nil {
		t.Fatal("conflicting projected identity accepted")
	}
}

func seamChildAdmissionForPending(obs seam.ChildResultObservation) seam.ChildAdmission {
	return seam.ChildAdmission{WorkOriginID: obs.ChildWorkOriginID, Producer: obs.Producer, Child: obs.Child, Destination: obs.Parent}
}
