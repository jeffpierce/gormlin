package palace

// whiff_warnings_test.go — targeted regression support for what one whiff may
// write at WARN, and for the one failure the generation check existed for: a
// candidate shown with the text of a different revision than recall ranked.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestWhiffDegradedWarnsOncePerCause: a whiff whose embedder is down and whose
// recall then runs keyword-only on every segment lost context, so it warns,
// but once per cause with a count, never once per segment or candidate.
func TestWhiffDegradedWarnsOncePerCause(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{{"gate review", "alpha_gate_one and beta_gate_two were reviewed"}}, 20)
	authority := NewAuthorityProjection(f.store, f.log)
	pipeline := NewWhiffPipeline(WhiffPipelineConfig{
		Recall: NewRecallService(f.store, nil, authority, authority, f.log), Source: f.store,
		Embedder: &blockEmbedder{err: errors.New("embedding service down")}, Databases: []string{"main"}, Log: f.log})
	const prompt = "check alpha_gate_one, beta_gate_two, gamma_gate_three, delta_gate_four, epsilon_gate_five and zeta_gate_six before the review. The rest is prose about the review."
	f.logs.reset()
	observation := pipeline.Run(context.Background(), prompt, "")

	if !observation.Degraded || observation.PromptSegments != 6 {
		t.Fatalf("degraded=%v segments=%d; want a degraded run over six anchor segments", observation.Degraded, observation.PromptSegments)
	}
	warn, debug := slog.LevelWarn, slog.LevelDebug
	var warnings []string
	for _, record := range f.logs.matching(nil, "") {
		if record.level >= slog.LevelWarn {
			warnings = append(warnings, record.String())
		}
	}
	causes := map[string]string{}
	for _, record := range f.logs.matching(&warn, "whiff retrieval incomplete") {
		causes[record.attrs["cause_type"]] = record.attrs["occurrences"]
	}
	if len(warnings) != 2 || causes["segmentation_degraded"] != "1" || causes["recall_degraded"] != "6" {
		t.Fatalf("warnings for one degraded whiff = %d, want one per cause (segmentation_degraded x1, recall_degraded x6):\n%s",
			len(warnings), strings.Join(warnings, "\n"))
	}
	if repeats := len(f.logs.matching(&debug, "whiff retrieval incomplete")); repeats != 6 {
		t.Fatalf("per-occurrence lines at DEBUG = %d, want 6", repeats)
	}
	t.Logf("one degraded whiff wrote:\n%s\n%s", strings.Join(warnings, "\n"), whiffDoneLine(t, f))
}

// seamOnlyRecall hides the in-package recall's View-holding entry points, as a
// recall service other than the in-package one would: every segment is then
// ranked over a View the recall acquires itself.
type seamOnlyRecall struct{ seam.PalaceRecallService }

// editAfterAcquire saves one memory again right after the run takes its Views,
// so the recall's own View holds a newer revision of it than the run's.
type editAfterAcquire struct {
	*Store
	edit func()
}

func (s *editAfterAcquire) AcquireViews(ctx context.Context, databases []string) (ViewSet, error) {
	set, err := s.Store.AcquireViews(ctx, databases)
	s.edit()
	return set, err
}

// TestWhiffLeavesOutOnlyTheCandidateWhoseRevisionChanged is the failure the
// whole-database generation check was standing in for: a memory ranked and
// titled from one revision must not be shown with another revision's text.
// Only that candidate is left out; the database's other candidates stay.
func TestWhiffLeavesOutOnlyTheCandidateWhoseRevisionChanged(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"frost valve first ruling", "frost_valve_override stays off in winter"},
		{"frost valve second ruling", "frost_valve_override is logged when used"},
	}, 20)
	source := &editAfterAcquire{Store: f.store, edit: func() {
		f.write(t, 1, "frost valve first ruling", "frost_valve_override stays on after the review, changed", "")
	}}
	f.logs.reset()
	observation := f.pipeline(source, seamOnlyRecall{f.recall}).Run(context.Background(), "what did we decide about frost_valve_override", "")

	if observation.Degraded {
		t.Fatalf("a changed revision degraded the whiff: %s", observation.DegradedCause)
	}
	var subjects []string
	for _, hit := range observation.Payload.Hits {
		subjects = append(subjects, hit.Subject)
		if hit.MemoryID == 1 || strings.Contains(hit.Snippet, "changed") {
			t.Fatalf("hit %+v mixes two revisions of memory 1", hit)
		}
	}
	if len(subjects) != 1 || subjects[0] != "frost valve second ruling" {
		t.Fatalf("hits = %q, want the unchanged candidate only", subjects)
	}
	done := whiffDoneLine(t, f)
	if done.attrs["candidates_changed"] == "0" || done.attrs["views"] != "per_call" {
		t.Fatalf("whiff done = %s", done)
	}
	warn := slog.LevelWarn
	if lines := f.logs.matching(&warn, "whiff retrieval incomplete"); len(lines) != 0 {
		t.Fatalf("a changed revision warned: %v", lines)
	}
}

// TestWhiffRetrievalCauseIsPrefixedOnce: recall's own causes already start
// with "recall_"; the whiff's cause names the refusal without doubling it.
func TestWhiffRetrievalCauseIsPrefixedOnce(t *testing.T) {
	cases := map[string]error{
		"recall_query_too_long":         projectionRefused("too long", "recall_query_too_long"),
		"recall_projection_unavailable": projectionUnavailable("gone", CauseProjectionUnavailable),
		"recall_cancelled":              context.Canceled,
		"recall_refused":                errors.New("untyped"),
	}
	for want, err := range cases {
		if got := whiffRetrievalCause(err); got != want {
			t.Errorf("whiffRetrievalCause(%v) = %q, want %q", err, got, want)
		}
	}
}
