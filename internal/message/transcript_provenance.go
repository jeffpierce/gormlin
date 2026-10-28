package message

import "github.com/jeffpierce/gormlin/internal/seam"

// acceptedProvenance is who sent the accepted input (seam.ProvenanceOf).
func acceptedProvenance(cmd seam.SendCommand) *seam.TranscriptProvenance {
	return seam.ProvenanceOf(cmd.Origin)
}
