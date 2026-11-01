package codex

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

type recoveryEvidenceTransport struct {
	page     json.RawMessage
	failRead bool
}

func (*recoveryEvidenceTransport) Dial(context.Context, []string) error { return nil }
func (t *recoveryEvidenceTransport) Do(_ context.Context, method string, _ any) (json.RawMessage, error) {
	if method == "thread/read" {
		if t.failRead {
			return nil, errors.New("read unavailable")
		}
		return json.RawMessage(`{"thread":{"id":"thread","historyMode":"paginated","status":{"type":"notLoaded"}}}`), nil
	}
	return t.page, nil
}
func (*recoveryEvidenceTransport) Notifications() <-chan InboundMessage { return nil }
func (*recoveryEvidenceTransport) Close() error                         { return nil }

// Wave8's fresh observer reported interrupted while the original owner was
// streaming. The exact active response had completedAt:null; true aborted and
// completed controls had timestamps matching durable native terminal events.
func TestRecoveryRequiresExplicitTerminalMetadata(t *testing.T) {
	transport := &recoveryEvidenceTransport{}
	inspector := NewRecoveryInspector(func() Transport { return transport }, nil)
	target := seam.RecoveryObservation{ThreadID: "thread", TurnID: "turn", CredentialSource: "profile"}
	for _, sample := range []struct {
		name, raw, state string
		qualified        bool
	}{
		{"live_false_interrupted", `{"data":[{"id":"turn","status":"interrupted","startedAt":1789716361,"completedAt":null,"durationMs":null}]}`, "unavailable", false},
		{"same_turn_after_owner_cancel", `{"data":[{"id":"turn","status":"interrupted","startedAt":1789716361,"completedAt":1789716503,"durationMs":141407}]}`, "interrupted", true},
		{"durable_completed", `{"data":[{"id":"turn","status":"completed","startedAt":1789715813,"completedAt":1789716009,"durationMs":196879}]}`, "completed", true},
	} {
		t.Run(sample.name, func(t *testing.T) {
			transport.page = json.RawMessage(sample.raw)
			observed := inspector.inspectConnected(context.Background(), transport, target)
			if observed.State != sample.state || observed.Qualified != sample.qualified {
				t.Fatalf("wrong terminal evidence classification: %+v", observed)
			}
			if !sample.qualified && (observed.Reason != "terminal_evidence_missing" || observed.ReportedTurnStatus != "interrupted") {
				t.Fatalf("missing body-free explanation of synthesized status: %+v", observed)
			}
			target = observed
		})
	}
	transport.failRead = true
	observed := inspector.inspectConnected(context.Background(), transport, target)
	if observed.Qualified || observed.CompletedAt != nil || observed.State != "unavailable" {
		t.Fatalf("failed recheck retained earlier terminal qualification: %+v", observed)
	}
}
