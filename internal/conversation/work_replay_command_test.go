package conversation

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestWorkReplayCommandRejectsDuplicatePosting(t *testing.T) {
	ctx := context.Background()
	s, files, _, accepted, origin := workReplayFixture(t)
	first, _ := json.Marshal(accepted)
	if _, err := files.AppendAdmission(ctx, "conv", "operation", 1, first, origin); err != nil {
		t.Fatal(err)
	}
	secondAccepted := accepted
	secondAccepted.OperationID = "second-operation"
	secondAccepted.ReceiptID = "second-receipt"
	second, _ := json.Marshal(secondAccepted)
	if _, err := files.AppendAdmission(ctx, "conv", "second-operation", 1, second, origin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.readRetainedWorkCommand(ctx, "conv", "cmd"); err == nil || !strings.Contains(err.Error(), "duplicate retained command") {
		t.Fatalf("duplicate command was accepted: %v", err)
	}
}

func TestWorkReplayCommandRefusesUnknownLegacyIdentity(t *testing.T) {
	ctx := context.Background()
	s, files, _, _, origin := workReplayFixture(t)
	if _, err := files.AppendAdmission(ctx, "conv", "operation", 1, []byte(`{}`), origin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.readRetainedWorkCommand(ctx, "conv", "cmd"); err == nil || !strings.Contains(err.Error(), "legacy command identity is unknown") {
		t.Fatalf("unknown legacy identity was treated as absence: %v", err)
	}
}

func TestWorkReplayCommandRequiresStrictCompleteTail(t *testing.T) {
	ctx := context.Background()
	s, files, _, accepted, origin := workReplayFixture(t)
	raw, _ := json.Marshal(accepted)
	if _, err := files.AppendAdmission(ctx, "conv", "operation", 1, raw, origin); err != nil {
		t.Fatal(err)
	}
	path, _, err := files.path("conv")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"kind":"admission"`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.readRetainedWorkCommand(ctx, "conv", "cmd"); err == nil {
		t.Fatal("strict command lookup accepted a torn tail")
	}
}
