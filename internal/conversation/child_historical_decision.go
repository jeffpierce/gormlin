package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// verifyHistoricalAdmissionDecision checks that an immutable job observation
// still names the original decision and preserves its actual outcome and reason.
func (s *Store) verifyHistoricalAdmissionDecision(ctx context.Context, producer *WorkProducer, saved seam.ChildResultObservation) error {
	if saved.Source.Kind != childSourceAdmission {
		return nil
	}
	actual, err := resolveChildOutcome(ctx, producer, saved.ChildWorkOriginID, saved.Source)
	if err != nil {
		return err
	}
	if actual.Producer != saved.Producer || actual.Child != saved.Child || actual.Parent != saved.Parent || actual.Source != saved.Source ||
		actual.DecisionID != saved.DecisionID || actual.Outcome != saved.Outcome || !actual.SourceObservedAt.Equal(saved.SourceObservedAt) ||
		!reflect.DeepEqual(actual.Error, saved.Error) || !reflect.DeepEqual(actual.Hold, saved.Hold) || saved.Response != nil ||
		saved.FinalAssistantReport != nil || saved.FinalAssistantContent != nil || saved.InvocationID != "" || saved.OriginalOperationID != "" {
		return admissionConflict("child_decision_observation_changed", "The saved admission decision differs from its original source.")
	}
	return nil
}
