package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRootlessLegacyGrantNeedsTheAuthenticatedOperator(t *testing.T) {
	ctx := context.Background()
	store, _, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	if _, err := store.transcriptFiles.AppendResult(ctx, string(id), "legacy-turn", 0,
		json.RawMessage(`{"standing_agent_id":"legacy-agent","conversation_head_id":"legacy-head"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	attach, err := openAttachment(ctx, endpoint, id)
	if err != nil {
		t.Fatal(err)
	}
	actor := &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: endpoint, ConversationID: id, AttachmentID: attach.AttachmentID, AttachmentRevision: attach.Revision}}
	cmd := seam.SendCommand{ConversationID: id, StandingAgentID: "legacy-agent", Origin: actor}
	if grant, delegated, err := store.ReadDelegatedTurnGrant(ctx, cmd); grant != nil || delegated || err != nil {
		t.Fatalf("interactive rootless read: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
	operator, inboxOrigin, queuedCmd := true, *actor, cmd
	inboxOrigin.InboxOperator = &operator
	queuedCmd.Origin = &inboxOrigin
	if grant, delegated, err := store.ReadDelegatedTurnGrant(ctx, queuedCmd); grant != nil || delegated || err != nil {
		t.Fatalf("operator-only rootless inbox: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
	for _, check := range []struct {
		name   string
		change func(*seam.SendCommand, *seam.AcceptedOrigin)
	}{
		{"wrong agent", func(c *seam.SendCommand, _ *seam.AcceptedOrigin) { c.StandingAgentID = "different" }},
		{"unauthenticated", func(_ *seam.SendCommand, a *seam.AcceptedOrigin) { a.Endpoint.PrincipalID = "different" }},
		{"automated inbox", func(_ *seam.SendCommand, a *seam.AcceptedOrigin) { flag := false; a.InboxOperator = &flag }},
		{"work wake", func(_ *seam.SendCommand, a *seam.AcceptedOrigin) {
			a.Kind = "work"
			a.Work = &seam.AcceptedWorkOrigin{OriginKind: "wake"}
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			trial, origin := cmd, *actor
			trial.Origin = &origin
			check.change(&trial, &origin)
			if g, _, err := store.ReadDelegatedTurnGrant(ctx, trial); g != nil || err == nil {
				t.Fatalf("%s minted authority: grant=%+v err=%v", check.name, g, err)
			}
		})
	}
	if _, err := store.transcriptFiles.AppendAdmission(ctx, string(id), "new-operator-turn", 0, json.RawMessage(`{}`), *actor); err != nil {
		t.Fatal(err)
	}
	path, _, err := store.transcriptFiles.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Lookahead identifies the following message without reading its large
	// body. A scan of all lines would fail on this unsupported fragment.
	_, writeErr := file.WriteString(`{"kind":"message","message":"` + strings.Repeat("x", 2<<20))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedTurnGrant(ctx, cmd); grant != nil || delegated || err != nil {
		t.Fatalf("second operator read with long history: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}
	// A known older assignment for this exact coordinate must win over
	// legacy result ownership, even while the operator has its chat open.
	child := seam.ConversationCoordinate{ConversationID: id, StandingAgentID: cmd.StandingAgentID, HeadID: "legacy-head"}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(),
		CommandID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Child: child, ProducerRevision: 1, CreatedAt: time.Now().UTC(),
		Producer: seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "old-parent-operation",
			PrincipalID: endpoint.PrincipalID, StandingAgentID: "old-parent-agent", ConversationID: "old-parent"}}
	if err := store.saveChildOrigin(childOriginRecord{Admission: admission}); err != nil {
		t.Fatal(err)
	}
	if grant, delegated, err := store.ReadDelegatedTurnGrant(ctx, cmd); grant != nil || !delegated || err != nil {
		t.Fatalf("known child missing its grant: grant=%+v delegated=%v err=%v", grant, delegated, err)
	}

}

func TestUnavailableGrantTranscriptNamesAReadFailure(t *testing.T) {
	store, _, _ := rehomeFixture(t)
	_, _, err := store.ReadDelegatedTurnGrant(context.Background(), seam.SendCommand{ConversationID: seam.NewOpaqueID()})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "conversation_grant_transcript_unavailable" ||
		typed.Retryability != seam.RetryExplicitPolicyOnly || typed.Resumption != seam.ResumptionManual {
		t.Fatalf("missing transcript = %#v", err)
	}
}
