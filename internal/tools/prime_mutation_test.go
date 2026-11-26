package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fullAuthorityReader func(seam.OpaqueID) bool

func (f fullAuthorityReader) HasStandingAgentFullAuthority(id seam.OpaqueID) bool { return f(id) }

func TestPrimeMutationAuthority(t *testing.T) {
	notOperator := false
	for _, tc := range []struct {
		name, origin, work, producer, faceRole, wantProvenance, wantRefusal string
		role                                                                seam.OpaqueID
		inboxOperator                                                       *bool
		granted, delegated, unreadable, noAccepted, badFaceStamp            bool
	}{
		{name: "primary", role: seam.StandingAgentID, origin: "local-gui", wantProvenance: "primary_prime_turn"},
		{name: "wake", role: seam.StandingAgentID, origin: "local-gui", inboxOperator: &notOperator, wantProvenance: "prime_wake"},
		{name: "prime face", role: seam.StandingAgentID, origin: seam.FaceOriginKind, faceRole: string(seam.StandingAgentID), noAccepted: true, wantProvenance: "tool_face"},
		{name: "child", role: seam.StandingAgentID, origin: "work", work: "child", producer: seam.MessageWorkProducerKind, wantProvenance: "spawned_child", wantRefusal: "delegated_work"},
		{name: "DAG", role: seam.StandingAgentID, origin: "work", work: "child", producer: seam.DAGRunWorkProducerKind, wantProvenance: "dag_worker", wantRefusal: "delegated_work"},
		{name: "unknown work", role: seam.StandingAgentID, origin: "work", work: "other", wantProvenance: "work", wantRefusal: "unsupported_work_origin"},
		{name: "child inbox", role: seam.StandingAgentID, origin: "local-gui", inboxOperator: &notOperator, delegated: true, wantProvenance: "child_conversation", wantRefusal: "delegated_work"},
		{name: "unreadable lineage", role: seam.StandingAgentID, origin: "local-gui", unreadable: true, wantProvenance: "attached_turn", wantRefusal: "conversation_provenance_unavailable"},
		{name: "role only", role: seam.StandingAgentID, origin: "local-gui", noAccepted: true, wantProvenance: "unknown", wantRefusal: "accepted_turn_provenance_missing"},
		{name: "other role", role: "agent:worker:main", origin: "local-gui", wantProvenance: "unknown", wantRefusal: seam.StandingAgentLacksFullAuthority},
		{name: "granted primary", role: "agent:worker:main", origin: "local-gui", granted: true, wantProvenance: "primary_agent_turn"},
		{name: "granted wake", role: "agent:worker:main", origin: "local-gui", granted: true, inboxOperator: &notOperator, wantProvenance: "agent_wake"},
		{name: "granted child inbox", role: "agent:worker:main", origin: "local-gui", granted: true, delegated: true, wantProvenance: "child_conversation", wantRefusal: "delegated_work"},
		{name: "granted worker", role: "agent:worker:main", origin: "work", granted: true, work: "child", producer: seam.DAGRunWorkProducerKind, wantProvenance: "dag_worker", wantRefusal: "delegated_work"},
		{name: "granted face", role: "agent:worker:main", origin: seam.FaceOriginKind, granted: true, faceRole: "agent:worker:main", wantProvenance: "tool_face", wantRefusal: "face_role_is_not_prime"},
		{name: "other face role", role: seam.StandingAgentID, origin: seam.FaceOriginKind, faceRole: "agent:worker:main", wantProvenance: "tool_face", wantRefusal: "face_role_is_not_prime"},
		{name: "wrong face operation", role: seam.StandingAgentID, origin: seam.FaceOriginKind, faceRole: string(seam.StandingAgentID), badFaceStamp: true, wantProvenance: "tool_face", wantRefusal: "face_provenance_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithOrigin(context.Background(), Origin{Kind: tc.origin})
			exec := ExecutionContext{StandingAgentID: tc.role, OperationID: "op", IsDelegatedConversation: func(context.Context) (bool, error) {
				if tc.unreadable {
					return false, errors.New("unreadable")
				}
				return tc.delegated, nil
			}}
			if !tc.noAccepted {
				exec.AcceptedOrigin = &seam.AcceptedOrigin{Kind: tc.origin, InboxOperator: tc.inboxOperator,
					AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conversation", AttachmentID: "attachment"}}
			}
			if tc.work != "" {
				exec.AcceptedOrigin.Work = &seam.AcceptedWorkOrigin{OriginKind: tc.work, Producer: seam.WorkProducerIdentity{Kind: tc.producer}}
			}
			if tc.faceRole != "" {
				operation := string(exec.OperationID)
				if tc.badFaceStamp {
					operation = "other-op"
				}
				ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindToolFace, OperationID: operation, FaceRole: tc.faceRole})
			}

			granted := tc.granted
			exec.StandingAgentAuthority = fullAuthorityReader(func(id seam.OpaqueID) bool { return id == tc.role && granted })
			ctx = WithExecutionContext(ctx, exec)
			gotProvenance, gotRefusal := PrimeMutationAuthority(ctx)
			if gotProvenance != tc.wantProvenance || gotRefusal != tc.wantRefusal {
				t.Fatalf("provenance = %q, refusal = %q, want %q, %q", gotProvenance, gotRefusal, tc.wantProvenance, tc.wantRefusal)
			}
			if gotProvenance == seam.PrimaryAgentTurnProvenance || gotProvenance == seam.AgentWakeProvenance {
				granted = false
				if _, refusal := PrimeMutationAuthority(ctx); refusal != seam.StandingAgentLacksFullAuthority {
					t.Fatalf("existing turn kept a revoked grant: %q", refusal)
				}
			}
		})
	}
}
