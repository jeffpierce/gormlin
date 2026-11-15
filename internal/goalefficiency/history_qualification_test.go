package goalefficiency

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type historyEvidenceReader struct {
	current bool
	err     error
}

func (r historyEvidenceReader) ReadGoalSpecRevision(context.Context, seam.OpaqueID, seam.OpaqueID, uint64) (seam.GoalSpecRevision, error) {
	return seam.GoalSpecRevision{}, nil
}
func (r historyEvidenceReader) EfficiencyCompletionCurrent(context.Context, seam.OpaqueID, seam.GoalEfficiencyCompletion) (bool, error) {
	return r.current, r.err
}

func TestHistoricalAssessmentQualification(t *testing.T) {
	original := seam.GoalEfficiencyAssessment{Eligibility: "eligible", Token: seam.GoalEfficiencyMetricResult{State: "eligible", Coverage: "complete"},
		Money: seam.GoalEfficiencyMetricResult{State: "unconfigured"}, LinkedCompletions: []seam.GoalEfficiencyCompletion{{GoalID: "goal"}}}
	for _, tc := range []struct {
		name    string
		current bool
		err     error
		want    seam.GoalEfficiencyState
	}{
		{"current", true, nil, "eligible"}, {"changed", false, nil, "incomplete"}, {"unavailable", false, errors.New("read failed"), "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &Service{specs: historyEvidenceReader{current: tc.current, err: tc.err}}
			got := service.qualifyHistoricalAssessment(context.Background(), "principal", original)
			if got.Eligibility != tc.want {
				t.Fatalf("eligibility = %s", got.Eligibility)
			}
			if original.Eligibility != "eligible" || original.Token.State != "eligible" {
				t.Fatal("stored assessment was mutated")
			}
		})
	}
}
