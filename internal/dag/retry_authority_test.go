package dag

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestFullAuthorityRulesAcrossDAGRunsOnlyFromOwnTurns(t *testing.T) {
	f := newRetryFixture(t)
	agent := seam.OpaqueID("agent:assistant:main")
	accepted := seam.Accepted{
		Envelope:        seam.Envelope{OperationID: "op"},
		StandingAgentID: agent, ConversationID: "assistant-main",
	}
	ctx := tools.WithOrigin(f.ctx, tools.Origin{Kind: seam.WriterKindLocalGUI})
	authority := config.NewAuthority(config.Config{StandingAgentFullAuthority: map[seam.OpaqueID]bool{agent: true}}, nil)
	delegated := false
	execution := tools.ExecutionContext{StandingAgentAuthority: authority, StandingAgentID: agent, OperationID: accepted.OperationID,
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI, AttachmentCoordinate: seam.AttachmentCoordinate{
			AttachmentID: "attachment", ConversationID: accepted.ConversationID,
		}},
		IsDelegatedConversation: func(context.Context) (bool, error) { return delegated, nil },
	}
	f.s.spawnParent = func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, bool, error) {
		return seam.ConversationCoordinate{}, false, nil
	}
	for _, tc := range []struct {
		agent     seam.OpaqueID
		authority seam.StandingAgentAuthorityReader
		delegated bool
		want      string
	}{
		{agent, nil, false, ""},
		{agent, authority, false, seam.PrimaryAgentTurnProvenance},
		{agent, authority, true, ""},
		{seam.StandingAgentID, nil, false, "primary_prime_turn"},
	} {
		delegated = tc.delegated
		accepted.StandingAgentID, execution.StandingAgentID, execution.StandingAgentAuthority = tc.agent, tc.agent, tc.authority
		ok, via, err := f.s.mayRule(tools.WithExecutionContext(ctx, execution), f.parent, accepted)
		if err != nil || ok != (tc.want != "") || via != tc.want {
			t.Fatalf("%s delegated=%t: %t via %q, %v, want %q", tc.agent, tc.delegated, ok, via, err, tc.want)
		}
	}
}

// Retry and rulings are open to the agent that started the run and to every agent
// above it in the spawn chain, up to Prime (gormlin:157). The chain is read at
// the moment of the call from the spawn links; an agent outside it is refused.
func TestRetryByAnAgentAboveTheSubmitter(t *testing.T) {
	f := newRetryFixture(t)
	first, _ := f.admit("task")
	f.restartInterrupted(first)

	prime := seam.ConversationCoordinate{ConversationID: "prime-main", StandingAgentID: "agent:prime:main", HeadID: "head"}
	inner := f.s.acceptedCaller
	f.s.acceptedCaller = func(ctx context.Context, actor seam.LiveControlActor) (seam.Accepted, error) {
		if actor.OperationID == "op-prime" {
			return seam.Accepted{ConversationID: prime.ConversationID, StandingAgentID: prime.StandingAgentID}, nil
		}
		return inner(ctx, actor)
	}
	f.s.spawnParent = func(_ context.Context, child seam.OpaqueID) (seam.ConversationCoordinate, bool, error) {
		if child == f.parent.ConversationID {
			return prime, true, nil // the run's submitter was spawned by Prime
		}
		return seam.ConversationCoordinate{}, false, nil
	}

	if _, err := f.retry("task", first, "op-other"); refusalCause(err) != "retry_not_parent" {
		t.Fatalf("an agent outside the spawn chain must be refused: %v", err)
	}
	out, err := f.retry("task", first, "op-prime")
	if err != nil || out.Disposition != "retried" {
		t.Fatalf("the agent above the submitter must be allowed: %+v %v", out, err)
	}

	// A chain that never ends is bounded and refuses.
	f.s.spawnParent = func(_ context.Context, child seam.OpaqueID) (seam.ConversationCoordinate, bool, error) {
		return seam.ConversationCoordinate{ConversationID: child + "+", StandingAgentID: "agent-x", HeadID: "head"}, true, nil
	}
	if allowed, _, err := f.s.mayRule(f.ctx, f.parent, seam.Accepted{ConversationID: "nobody", StandingAgentID: "nobody-agent"}); allowed || err != nil {
		t.Fatalf("an endless chain must end with a refusal: %v %v", allowed, err)
	}
	f.s.spawnParent = func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, bool, error) {
		return seam.ConversationCoordinate{}, false, errors.New("links unreadable")
	}
	if _, _, err := f.s.mayRule(f.ctx, f.parent, seam.Accepted{ConversationID: "nobody", StandingAgentID: "nobody-agent"}); err == nil {
		t.Fatal("an unreadable spawn link must be an error, not a silent refusal")
	}
}
