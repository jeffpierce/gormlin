package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// commitProvenance is who sent a turn's user message, from the accepted
// origin this process holds for the operation (seam.ProvenanceOf). It is
// written on the user message line, so a transcript states its own sources.
func commitProvenance(operationID string) *seam.TranscriptProvenance {
	intent, _ := dispatchIntentFor(operationID)
	return seam.ProvenanceOf(&intent.Origin)
}
