package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayPayload is part of an admission line, not a separate ledger.
type workReplayPayload struct {
	Version  int                      `json:"version"`
	Sequence uint64                   `json:"sequence"`
	Command  seam.WorkDispatchCommand `json:"command"`
}

func normalizedWorkSequence(sequence uint64) uint64 {
	if sequence == 0 {
		return 1
	}
	return sequence
}
