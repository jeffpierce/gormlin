package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouterSendGUIGuardErrorPresentation(t *testing.T) {
	journal := func(code seam.Code, kind string) error {
		return fmt.Errorf("wrapped TOKEN=private-value: %w", seam.TypedError{Code: code, CauseType: seam.RefusalRevisionConflict,
			Message: "SECRET=private-value", UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: kind, Message: "private-value"}})
	}
	for _, tc := range []struct {
		name     string
		err      error
		code     seam.Code
		contains string
		cause    seam.RefusalCause
	}{
		{"identity", journal(seam.CodeConversationActionConflict, "command_identity_conflict"), seam.CodeConversationActionConflict, "conflicts with a saved request", seam.RefusalRevisionConflict},
		{"reconcile identity", journal(seam.CodeConversationActionConflict, "command_reconcile_identity"), seam.CodeConversationActionConflict, "conflicts with a saved request", seam.RefusalRevisionConflict},
		{"admitted", journal(seam.CodeConversationActionConflict, "command_already_admitted"), seam.CodeConversationActionConflict, "already accepted", seam.RefusalRevisionConflict},
		{"uncertain", journal(seam.CodeRouteUnavailable, "command_effect_uncertain"), seam.CodeRouteUnavailable, "may already be on its way", seam.RefusalRevisionConflict},
		{"in progress", journal(seam.CodeRouteUnavailable, "command_in_progress"), seam.CodeRouteUnavailable, "still being sent", seam.RefusalRevisionConflict},
		{"ambiguous", journal(seam.CodeRouteUnavailable, "command_ownership_ambiguous"), seam.CodeRouteUnavailable, "unclear whether", seam.RefusalRevisionConflict},
		{"unsettled", &seam.WorkAdmissionUnsettledError{OperationID: "operation-1", Cause: errors.New("private-value")}, seam.CodeUnsafeRetry, "unclear whether", seam.RefusalUnclassified},
		{"unsettled unsafe identity", &seam.WorkAdmissionUnsettledError{OperationID: "sk-proj-abcdefghijklmnop", Cause: errors.New("private-value")}, seam.CodeUnsafeRetry, "unclear whether", seam.RefusalUnclassified},
		{"untyped", errors.New("TOKEN=private-value"), seam.CodeRouteUnavailable, "unclear whether", seam.RefusalUnclassified},
		{"shutdown", seam.TypedError{Code: seam.CodePolicyUnavailable, UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: seam.HostShutdownCauseType}}, seam.CodePolicyUnavailable, "was not sent", seam.RefusalDependencyUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := &fakePageChannel{}
			var logs bytes.Buffer
			auth := &fakeAuthority{sendFunc: func(_ context.Context, cmd seam.SendCommand, _ message.Sink) (seam.Accepted, error) {
				if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
					t.Error("send did not retain GUI origin")
				}
				return seam.Accepted{}, tc.err
			}}
			deps := guiDeps(auth)
			deps.Log = slog.New(slog.NewTextHandler(&logs, nil))
			defer deps.Lanes.Close(context.Background())
			Attach(channel, deps)
			channel.invoke("command", rawEnvelope(t, SchemaMessageSend, "correlation", map[string]any{
				"command_id": "command", "conversation_id": "conversation", "model_binding_id": "binding-1", "execution_mode": "ordinary", "expected_binding": guiBindingIntent(), "attachment_id": "attachment", "attachment_revision": 1,
			}))
			waitForPosts(t, channel, 1)
			reply, ok := channel.snapshot()[0].payload.(errorPayload)
			if !ok || reply.Payload.Code != tc.code || !strings.Contains(reply.Payload.Message, tc.contains) || reply.Payload.CauseType != tc.cause {
				t.Fatalf("wrong bridge refusal: %+v", reply)
			}
			if kind := sendTypedError(tc.err).UnderlyingCause.Type; kind != "" && !strings.Contains(logs.String(), "reason="+kind) {
				t.Fatalf("missing send diagnostic for %s: %s", kind, logs.String())
			}
			if len([]rune(reply.Payload.Message)) > 240 || strings.Contains(reply.Payload.Message, "private-value") || strings.Contains(logs.String(), "private-value") || strings.Contains(reply.Payload.Message, "sk-proj-abcdefghijklmnop") || strings.Contains(logs.String(), "sk-proj-abcdefghijklmnop") {
				t.Fatalf("unbounded or unsafe reply/log: %+v %s", reply.Payload, logs.String())
			}
		})
	}
}
