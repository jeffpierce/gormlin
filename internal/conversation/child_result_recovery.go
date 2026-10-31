package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Provider recovery (previews, adoption events, attempt states) lives only in
// the process that ran it. A recovered completion is therefore not a source a
// child result can be captured from after the fact: the adopted assistant
// message is in the child's transcript, which the provider-result source reads.
func resolveRecoveredCompletion(_ context.Context, _ *WorkProducer, _ childOriginEvidence, out *seam.ChildResultObservation) error {
	return admissionProtocol("child_result_recovery_not_retained",
		"Provider recovery evidence is not kept after the run that produced it; read this child's result from its transcript. source="+out.Source.Kind)
}

// Recovery retirement is held in the same in-process recovery state.
func resolveRecoveryRetirement(_ context.Context, _ *WorkProducer, _ childOriginEvidence, out *seam.ChildResultObservation) error {
	return admissionProtocol("child_result_recovery_not_retained",
		"Provider recovery evidence is not kept after the run that produced it; read this child's result from its transcript. source="+out.Source.Kind)
}
