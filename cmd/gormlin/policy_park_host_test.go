package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// undecodableParkStore claims a park whose checkpoint fails decode outside any
// summary state (an unknown top-level field).
type undecodableParkStore struct{ seam.MessageStore }

func (undecodableParkStore) ClaimPolicyPark(_ context.Context, operation, park seam.OpaqueID) (seam.PolicyParkContinuation, error) {
	return seam.PolicyParkContinuation{ParkID: park, Checkpoint: seam.PolicyParkCheckpoint{SchemaVersion: seam.PolicyParkCheckpointSchema,
		OperationID: operation, PendingAttemptID: park, Phase: "dispatch", State: []byte(`{"pending":{},"surprise":1}`)}}, nil
}

func (undecodableParkStore) ReadPolicyParkRuntime(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (seam.PolicyParkRuntime, error) {
	return seam.PolicyParkRuntime{}, nil
}

// gormlin_bugs:610: a park that will not restore names the real error text, not
// only its Go type, once per change of cause.
func TestRecoveryPendingLogsTheRealDecodeError(t *testing.T) {
	authority := message.New(message.Config{Store: undecodableParkStore{}, PolicyParks: true})
	t.Cleanup(authority.Close)
	err := authority.RestorePolicyPark(context.Background(), "operation", "park", policyJournalSink{})
	if err == nil {
		t.Fatal("an undecodable park restored")
	}
	var logs bytes.Buffer
	h := &policyParkHost{log: slog.New(slog.NewTextHandler(&logs, nil)), lastCauses: map[seam.OpaqueID]string{}}
	h.observeError("park", err)
	h.observeError("park", err)
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "policypark.recovery_pending") || !strings.Contains(lines[0], "cause_type=*fmt.wrapError") ||
		!strings.Contains(lines[0], `unknown field \"surprise\"`) {
		t.Fatalf("want one WARN naming the decode error's own text: %q", lines)
	}
	t.Logf("%s", lines[0])
}
