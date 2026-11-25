package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalChildAttributionUsesExactDurableInvocation(t *testing.T) {
	ctx := context.Background()
	profile := t.TempDir()
	root := filepath.Join(profile, "transcripts")
	h, err := homes.Open(profile, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = files.AppendFact(ctx, "child-conversation", factRoot, ConversationRoot{StandingAgentID: "child-agent", AdmissionCoverageVersion: 1}); err != nil {
		t.Fatal(err)
	}
	child := seam.ChildAdmission{WorkOriginID: "child-origin", OperationID: "child-admission-operation",
		Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: "parent-op", PrincipalID: "principal", StandingAgentID: "parent-agent", ConversationID: "parent-conversation"},
		Child:    seam.ConversationCoordinate{ConversationID: "child-conversation", StandingAgentID: "child-agent"}}
	work := seam.AcceptedWorkOrigin{WorkOriginID: child.WorkOriginID, OriginOperationID: child.OperationID,
		InvocationID: "invocation", OriginKind: "child", Producer: child.Producer}
	appendAdmission := func(op seam.OpaqueID, origin seam.AcceptedOrigin, standing seam.OpaqueID) {
		t.Helper()
		payload, e := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: op}, ConversationID: child.Child.ConversationID, StandingAgentID: standing, State: seam.AcceptanceAccepted})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = files.AppendAdmission(ctx, string(child.Child.ConversationID), string(op), 0, payload, origin); e != nil {
			t.Fatal(e)
		}
	}
	appendAdmission("original", seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.Child.ConversationID}, Work: &work}, child.Child.StandingAgentID)
	later := work
	later.InvocationID = "later-invocation"
	appendAdmission("later-work", seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.Child.ConversationID}, Work: &later}, child.Child.StandingAgentID)
	appendAdmission("later-unrelated", seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.Child.ConversationID}}, child.Child.StandingAgentID)
	files, err = NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := files.goalChildInvocation(ctx, child)
	if err != nil || got != "original" {
		t.Fatalf("original invocation = %q, %v", got, err)
	}
	if files.loads.Load() != 0 || files.openState("child-conversation") != nil {
		t.Fatalf("finding the invocation parsed the transcript into memory (loads=%d)", files.loads.Load())
	}
	store := NewStore(h, nil)
	store.transcriptFiles = files
	if err = store.saveChildOrigin(childOriginRecord{Admission: child}); err != nil {
		t.Fatal(err)
	}
	// A fresh store reconstructs the saved child, as the startup recovery path does.
	store = NewStore(h, nil)
	store.transcriptFiles = files
	source, err := store.ReadGoalChildAttributionSource(ctx, "parent-op", child.WorkOriginID)
	if err != nil || source.OperationID != "original" || source.WorkOriginID != child.WorkOriginID {
		t.Fatalf("reopened source = %+v, %v", source, err)
	}
	bad := work
	bad.Producer.PrincipalID = "another-principal"
	appendAdmission("conflicting", seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.Child.ConversationID}, Work: &bad}, child.Child.StandingAgentID)
	if _, err = files.goalChildInvocation(ctx, child); err == nil {
		t.Fatal("conflicting origin was accepted")
	}
	legacy, err := NewTranscriptFiles(filepath.Join(t.TempDir(), "legacy"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: "legacy-work"}, ConversationID: child.Child.ConversationID, StandingAgentID: child.Child.StandingAgentID, State: seam.AcceptanceAccepted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.AppendAdmission(ctx, string(child.Child.ConversationID), "legacy-work", 0, raw, seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: child.Child.ConversationID}, Work: &work}); err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.goalChildInvocation(ctx, child); err == nil {
		t.Fatal("legacy history without coverage proof was accepted")
	}
}
