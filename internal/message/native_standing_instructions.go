package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The continuation snapshot no longer carries legacy agent-definition history,
// so a resumed native conversation has no prior standing-agent text to quote.
func (a *Authority) nativeStandingInstructions(ctx context.Context, job *dispatchJob, history seam.Transcript, decision seam.ContinuationDecision) (seam.NativeStandingInstructionState, []seam.StandingAgentDefinition, *seam.TypedError) {
	return seam.NativeStandingInstructionState{Format: seam.NativeStandingInstructionFormat}, nil, nil
}
