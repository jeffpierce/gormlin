package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobSourceRetainedQualification(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coord := seam.ConversationCoordinate{ConversationID: "conv", StandingAgentID: "agent", HeadID: "head", Generation: 1}
	rev := seam.ConfigRevisionInt(1)
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conv"}}
	parent := seam.JobParent{OperationID: "op", CommandID: "cmd", ReceiptID: "receipt", UsageAttemptID: "usage", Conversation: coord, ConfigRevision: rev}
	producer := seam.JobProducer{PrincipalID: "principal", OperationID: "op", UsageAttemptID: "usage", ToolCallID: "call", ConversationID: "conv", StandingAgentID: "agent", ConfigRevision: rev, Origin: &origin}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "op", ConfigRevision: rev}, CommandID: "cmd", ReceiptID: "receipt", ConversationID: "conv", StandingAgentID: "agent", ConversationHeadID: "head", ExpectedConversationGeneration: 1, State: seam.AcceptanceAccepted}
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.transcriptFiles.AppendAdmission(ctx, "conv", "op", 0, raw, origin); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.recoverJobProducer(ctx, producer, parent, true); err != nil {
		t.Fatalf("retained exact qualification unavailable: %v", err)
	}
	wrong := parent
	wrong.ConfigRevision = seam.ConfigRevisionString("1")
	_, _, err = s.recoverJobProducer(ctx, producer, wrong, true)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "job_result_source_evidence_unavailable" {
		t.Fatalf("changed revision accepted: %v", err)
	}
	_, _, err = s.recoverJobProducer(ctx, producer, parent, false)
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "job_result_source_evidence_unavailable" {
		t.Fatalf("unproved legacy source accepted: %v", err)
	}
}
