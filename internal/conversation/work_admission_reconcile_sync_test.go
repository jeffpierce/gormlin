package conversation

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The exact admission is really appended, then marked as an uncertain local
// acknowledgement. Reconciliation must Sync/read it and never append a copy.
func TestWorkAdmissionReconcileSyncsExactPreviouslyAppendedLine(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	accepted.Delivery, accepted.Input, accepted.InboxItems = nil, &cmd.Input, cmd.InboxBatch
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendWorkAdmission(context.Background(), string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), raw, *cmd.Origin, dispatch.command); err != nil {
		t.Fatal(err)
	}
	s.transcriptFiles.markTranscriptUncertain(string(cmd.ConversationID))
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err != nil {
		t.Fatal(err)
	}
	path, _, err := s.transcriptFiles.path(string(cmd.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entry := admissionEntryID(string(cmd.ConversationID), string(accepted.OperationID))
	if got := strings.Count(string(contents), entry); got != 1 {
		t.Fatalf("exact admission line occurs %d times", got)
	}
	uncertain := s.transcriptFiles.isUncertain(string(cmd.ConversationID))
	if uncertain {
		t.Fatal("successful exact readback and Sync did not reconcile uncertainty")
	}
}
