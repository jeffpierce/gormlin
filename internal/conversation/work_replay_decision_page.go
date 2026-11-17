package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayDecisionPage is what a read of one conversation's retained work
// decisions found (scanDecisionPageConversation).
type workReplayDecisionPage struct {
	Sources                []seam.ChildOutcomeSource
	HasMore                bool
	HasAdmission           bool
	HasFinishedAdmission   bool
	HasUnfinishedAdmission bool
	AdmissionUnknown       bool
}
