package openai

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type tierObserver struct{ observation seam.UsageObservation }

func (o *tierObserver) BeforeEffect(context.Context, seam.UsageEffect) error { return nil }
func (o *tierObserver) Observe(_ context.Context, observation seam.UsageObservation) error {
	o.observation = observation
	return nil
}

func TestOpenAIObservedTierIsSeparateFromNumericFacts(t *testing.T) {
	observer := &tierObserver{}
	usage := withObservedServiceTier(nil, "openai.responses", "priority")
	if err := observeUsageSource(context.Background(), observer, usage, "req-1", true, "", "openai.responses"); err != nil {
		t.Fatal(err)
	}
	if observer.observation.ObservedServiceTier != "priority" {
		t.Fatalf("observed tier = %q", observer.observation.ObservedServiceTier)
	}
	if len(observer.observation.RawFacts) != 0 {
		t.Fatalf("tier polluted numeric facts: %s", observer.observation.RawFacts)
	}
}
