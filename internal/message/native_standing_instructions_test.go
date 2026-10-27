package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type historicalAgentResolver struct {
	t          *testing.T
	definition seam.StandingAgentDefinition
}

func (r historicalAgentResolver) ResolveStandingAgent(_ context.Context, revision seam.ConfigRevision, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	if revision.String() != "33" || id != "agent-1" {
		r.t.Fatalf("lookup escaped accepted history: %s %s", revision.String(), id)
	}
	copy := r.definition
	return &copy, nil
}
func (historicalAgentResolver) ResolveStandingAgentBinding(context.Context, seam.ConfigRevision, seam.OpaqueID) (seam.BindingCoordinate, error) {
	panic("historical attribution must not resolve or change a binding")
}

func TestNativeAttributionQuotesOnlyTheSameAgentDef(t *testing.T) {
	ref := seam.NativeAgentDefinitionRef{Definition: seam.AcceptedAgentDefinition{StandingAgentID: "agent-1", Revision: 6}, ConfigRevision: seam.ConfigRevisionInt(33)}
	old := seam.StandingAgentDefinition{StandingAgentID: "agent-1", Revision: 6, Instructions: "old exact instruction"}
	authority := &Authority{standingAgents: historicalAgentResolver{t: t, definition: old}}
	job := &dispatchJob{cmd: seam.SendCommand{StandingAgentID: "agent-1"}}
	history := seam.Transcript{Continuation: &seam.ContinuationSnapshot{LegacyAgentDefinitions: []seam.NativeAgentDefinitionRef{ref}}}
	decision := seam.ContinuationDecision{Mode: seam.ContinuationResume}
	state, bodies, failure := authority.nativeStandingInstructions(context.Background(), job, history, decision)
	if failure != nil || state.Format != seam.NativeStandingInstructionFormat || len(bodies) != 1 || bodies[0].Instructions != old.Instructions || len(state.LegacyDefinitions) != 1 {
		t.Fatalf("state=%#v bodies=%#v failure=%v", state, bodies, failure)
	}
	// A different agent_def entry now: its old text can't be reconstructed, so
	// it is not quoted as history, and the turn is not refused for it.
	old.Revision = 7
	authority.standingAgents = historicalAgentResolver{t: t, definition: old}
	state, bodies, failure = authority.nativeStandingInstructions(context.Background(), job, history, decision)
	if failure != nil || len(bodies) != 0 || len(state.LegacyDefinitions) != 0 {
		t.Fatalf("a different agent_def was quoted as history or refused the turn: bodies=%#v failure=%v", bodies, failure)
	}
	// Import selects a new native context: prior-thread bodies must not cross it.
	state, bodies, failure = authority.nativeStandingInstructions(context.Background(), job, history, seam.ContinuationDecision{Mode: seam.ContinuationImport})
	if failure != nil || len(bodies) != 0 || len(state.LegacyDefinitions) != 0 {
		t.Fatalf("history crossed import boundary: %#v %#v %v", state, bodies, failure)
	}
}
