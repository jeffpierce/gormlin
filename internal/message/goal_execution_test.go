package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalWorkAttributionUsesValidatedOriginKind(t *testing.T) {
	origin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
		WorkOriginID: "child-origin", OriginOperationID: "child-admission-operation",
		InvocationID: "invocation", OriginKind: "child",
		Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: "parent-operation"},
	}}
	role, parent, child := goalWorkAttribution(origin)
	if role != "delegated" || parent != "parent-operation" || child != "child-origin" {
		t.Fatalf("child origin attribution = (%q, %q, %q)", role, parent, child)
	}
}

func TestGoalWorkAttributionLeavesLocalOriginsPrimary(t *testing.T) {
	role, parent, child := goalWorkAttribution(&seam.AcceptedOrigin{Kind: "local-gui"})
	if role != "primary" || parent != "" || child != "" {
		t.Fatalf("local origin attribution = (%q, %q, %q)", role, parent, child)
	}
}

func TestGoalWorkAttributionKeepsKnownWakePrimary(t *testing.T) {
	origin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
		WorkOriginID: "wake-origin", OriginKind: "wake", Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind},
	}}
	role, parent, child := goalWorkAttribution(origin)
	if role != "primary" || parent != "" || child != "" {
		t.Fatalf("wake attribution = (%q, %q, %q)", role, parent, child)
	}
}

func TestGoalWorkAttributionDoesNotGuessUnknownWorkKind(t *testing.T) {
	for name, origin := range map[string]*seam.AcceptedOrigin{
		"legacy work without origin kind": {Kind: "work", Work: &seam.AcceptedWorkOrigin{
			WorkOriginID: "old-origin", Producer: seam.WorkProducerIdentity{Kind: "message"},
		}},
		"child missing parent producer": {Kind: "work", Work: &seam.AcceptedWorkOrigin{
			WorkOriginID: "child-origin", OriginKind: "child", OriginOperationID: "child-admission-operation",
			Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind},
		}},
		"shortened display label is not a producer kind": {Kind: "work", Work: &seam.AcceptedWorkOrigin{
			WorkOriginID: "child-origin", OriginKind: "child",
			Producer: seam.WorkProducerIdentity{Kind: "message", ResourceID: "parent-operation"},
		}},
		"non-message producer": {Kind: "work", Work: &seam.AcceptedWorkOrigin{
			WorkOriginID: "child-origin", OriginKind: "child", OriginOperationID: "child-admission-operation",
			Producer: seam.WorkProducerIdentity{Kind: "job", ResourceID: "unrelated-operation"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			role, parent, child := goalWorkAttribution(origin)
			if role != "" || parent != "" || child != "" {
				t.Fatalf("unknown work origin guessed attribution = (%q, %q, %q)", role, parent, child)
			}
		})
	}
}

func TestGoalHumanSourceUsesHostStampedInboxBatchBeforeDispatchMarker(t *testing.T) {
	operator := &seam.AcceptedOrigin{Kind: "local-gui", InboxOperator: boolPointer(true)}
	job := &dispatchJob{cmd: seam.SendCommand{Origin: operator, InboxBatch: []seam.InboxItem{
		{ItemID: "agent-result", Origin: "agent"},
		{ItemID: "operator-request", Origin: "operator"},
	}}}
	if got := goalHumanSource(job, ""); got != "operator-request" {
		t.Fatalf("operator inbox source = %q, want exact host-stamped item", got)
	}
}

func TestGoalHumanSourceDoesNotInferFromNonHumanWorkOrInbox(t *testing.T) {
	for name, origin := range map[string]*seam.AcceptedOrigin{
		"child work":   {Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child"}},
		"human absent": {Kind: "local-gui", InboxOperator: boolPointer(false)},
	} {
		t.Run(name, func(t *testing.T) {
			job := &dispatchJob{cmd: seam.SendCommand{Origin: origin, MessageID: "not-human", InboxBatch: []seam.InboxItem{{ItemID: "agent-item", Origin: "agent"}}}}
			if got := goalHumanSource(job, ""); got != "" {
				t.Fatalf("non-human source inferred as %q", got)
			}
		})
	}
}

func boolPointer(value bool) *bool { return &value }
