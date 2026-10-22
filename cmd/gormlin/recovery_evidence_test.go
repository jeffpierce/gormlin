package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func TestSyntheticInterruptionCannotReleaseRecovery(t *testing.T) {
	evidence := seam.RecoveryEvidence{
		Attempt:     seam.SavedProviderAttempt{OperationID: "attempt", State: "pending"},
		Observation: seam.RecoveryObservation{State: "unknown", ReportedTurnStatus: "interrupted", ThreadStatus: "notLoaded", Reason: "terminal_evidence_missing"},
	}
	classifier := hostClassifier{}
	view := classifier.ClassifyRecovery(context.Background(), evidence)
	if view.Qualified || view.RemoteState != "unknown" || view.ReasonCode != "terminal_evidence_missing" || len(view.AvailableActions) != 1 || view.AvailableActions[0] != "check_state" {
		t.Fatalf("synthetic interruption exposed an unsafe action: %+v", view)
	}
	if classifier.ClassifyRecoveryStop(context.Background(), evidence) == nil {
		t.Fatal("synthetic interruption authorized attachment or stop")
	}
}
