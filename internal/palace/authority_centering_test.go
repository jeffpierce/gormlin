package palace

// authority_centering_test.go — W-native. This is the test authority_centering.go's
// header names in place of the quarry's centering_test.go, centroid_test.go and
// centroid_staleness_probe_test.go, all three of which assert through a locked
// quarry *Engine's e.centroid / e.recallCentroid / the package-level SetCentering
// switch, none of which port. Every rule they asserted is asserted here over a View:
// the centroid is the mean of the cohort's usable vectors, it is confined to ONE
// cohort, archived rows are excluded, an empty cohort produces an ABSENT centroid
// rather than the origin, centering is an exact no-op when absent, and the enable
// bit travels in the request instead of a process-wide variable.
//
// authorityFakeView is this file's minimal View, shared with
// edge_class_classify_test.go. The seam's real AcquireView/View mechanics are
// covered by projection_seam_test.go; these are this leaf's own computations.

import (
	"context"
	"math"
	"testing"
)

type authorityFakeVector struct {
	id       int64
	vector   []float32
	archived bool
	cohort   VectorCohort
}

type authorityFakeView struct {
	database   string
	generation Generation
	memories   []Memory
	edges      []Edge
	vectors    []authorityFakeVector
}

var _ View = (*authorityFakeView)(nil)

func (v *authorityFakeView) Database() string       { return v.database }
func (v *authorityFakeView) Generation() Generation { return v.generation }
func (v *authorityFakeView) MemoryCount() int       { return len(v.memories) }
func (v *authorityFakeView) MemoryIDs() []int64 {
	ids := make([]int64, 0, len(v.memories))
	for _, memory := range v.memories {
		ids = append(ids, memory.ID)
	}
	return ids
}
func (v *authorityFakeView) Memory(id int64) (Memory, bool) {
	for _, memory := range v.memories {
		if memory.ID == id {
			return memory, true
		}
	}
	return Memory{}, false
}
func (v *authorityFakeView) EachMemory(_ context.Context, fn func(Memory) bool) error {
	for _, memory := range v.memories {
		if !fn(memory) {
			return nil
		}
	}
	return nil
}
func (v *authorityFakeView) EdgeCount() int        { return len(v.edges) }
func (v *authorityFakeView) OutEdges(int64) []Edge { return nil }
func (v *authorityFakeView) InEdges(int64) []Edge  { return nil }
func (v *authorityFakeView) EachEdge(_ context.Context, fn func(Edge) bool) error {
	for _, edge := range v.edges {
		if !fn(edge) {
			return nil
		}
	}
	return nil
}
func (v *authorityFakeView) VectorCohorts(context.Context) ([]VectorCohortStat, error) {
	return nil, nil
}

// EachVector honors the seam's contract: only vectors in the NAMED cohort are
// yielded, and the archived flag travels with each one (ruling 5).
func (v *authorityFakeView) EachVector(_ context.Context, cohort VectorCohort, fn func(int64, []float32, bool) bool) error {
	for _, row := range v.vectors {
		if row.cohort != cohort {
			continue
		}
		if !fn(row.id, row.vector, row.archived) {
			return nil
		}
	}
	return nil
}
func (v *authorityFakeView) Release() {}

var authorityTestCohort = VectorCohort{Model: "m", InputScheme: "s", ModelDigest: "d", Dimensions: 2}
var authorityOtherCohort = VectorCohort{Model: "other", InputScheme: "s", ModelDigest: "d2", Dimensions: 2}

func authorityCentroidView(rows ...authorityFakeVector) *authorityFakeView {
	return &authorityFakeView{database: "centering",
		generation: Generation{Database: "centering", Sequence: 3, Digest: "digest", GraphRevision: 2},
		vectors:    rows}
}

func TestComputeAuthorityCentroidAveragesTheCohortAndStampsItsGeneration(t *testing.T) {
	view := authorityCentroidView(
		authorityFakeVector{id: 1, vector: []float32{1, 3}, cohort: authorityTestCohort},
		authorityFakeVector{id: 2, vector: []float32{3, 1}, cohort: authorityTestCohort},
	)
	got, err := ComputeAuthorityCentroid(context.Background(), view, authorityTestCohort,
		CenteringPolicy{Enabled: true, ConfigRevision: 41})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if !got.Present() || got.Vectors != 2 || got.Dimensions != 2 {
		t.Fatalf("centroid = %+v, want two 2-dimensional vectors averaged", got)
	}
	if got.Centroid[0] != 2 || got.Centroid[1] != 2 {
		t.Fatalf("centroid = %v, want the mean (2,2)", got.Centroid)
	}
	if math.Abs(got.Norm-math.Sqrt(8)) > 1e-9 {
		t.Fatalf("norm = %v, want sqrt(8)", got.Norm)
	}
	if got.Generation != view.generation {
		t.Fatalf("generation = %+v, want the view's own %+v", got.Generation, view.generation)
	}
	if got.BuiltUnder.Cohort != authorityTestCohort || got.BuiltUnder.ConfigRevision != 41 {
		t.Fatalf("built under = %+v, want the pinned cohort at revision 41", got.BuiltUnder)
	}
}

// One cohort, never two: a vector from a superseded embedding profile is not
// averaged into the corpus a current read is scored against.
func TestComputeAuthorityCentroidIsConfinedToOneCohort(t *testing.T) {
	view := authorityCentroidView(
		authorityFakeVector{id: 1, vector: []float32{2, 2}, cohort: authorityTestCohort},
		authorityFakeVector{id: 2, vector: []float32{100, 100}, cohort: authorityOtherCohort},
	)
	got, err := ComputeAuthorityCentroid(context.Background(), view, authorityTestCohort,
		CenteringPolicy{Enabled: true})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if got.Vectors != 1 || got.Centroid[0] != 2 {
		t.Fatalf("centroid = %+v, want only the pinned cohort's one vector", got)
	}
}

// An archived memory is not in the corpus a read scores against, so it is excluded
// from the centre of it — and counted, so the exclusion is observable.
func TestComputeAuthorityCentroidExcludesArchivedRows(t *testing.T) {
	view := authorityCentroidView(
		authorityFakeVector{id: 1, vector: []float32{0, 0}, cohort: authorityTestCohort},
		authorityFakeVector{id: 2, vector: []float32{4, 4}, cohort: authorityTestCohort},
		authorityFakeVector{id: 3, vector: []float32{100, 100}, archived: true, cohort: authorityTestCohort},
	)
	got, err := ComputeAuthorityCentroid(context.Background(), view, authorityTestCohort,
		CenteringPolicy{Enabled: true})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if got.Vectors != 2 || got.Archived != 1 {
		t.Fatalf("counts = %d vectors, %d archived; want 2 and 1", got.Vectors, got.Archived)
	}
	if got.Centroid[0] != 2 || got.Centroid[1] != 2 {
		t.Fatalf("centroid = %v, want (2,2) with the archived row excluded", got.Centroid)
	}
}

// An empty cohort has an ABSENT centroid, not the origin: "this cohort is empty" and
// "the centre is zero" are different facts, and only one of them is safe to subtract.
func TestComputeAuthorityCentroidEmptyCohortIsAbsentNotOrigin(t *testing.T) {
	got, err := ComputeAuthorityCentroid(context.Background(), authorityCentroidView(),
		authorityTestCohort, CenteringPolicy{Enabled: true})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if got.Present() || got.Centroid != nil || got.Dimensions != 0 {
		t.Fatalf("empty-cohort centroid = %+v, want absent", got)
	}
}

// Disabled policy scans nothing and returns an absent centroid, so the opt-out is
// exact and costs nothing. This is what replaced the package-level switch.
func TestComputeAuthorityCentroidDisabledPolicyScansNothing(t *testing.T) {
	view := authorityCentroidView(authorityFakeVector{id: 1, vector: []float32{9, 9}, cohort: authorityTestCohort})
	got, err := ComputeAuthorityCentroid(context.Background(), view, authorityTestCohort,
		CenteringPolicy{Enabled: false, ConfigRevision: 7})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if got.Present() || got.Vectors != 0 {
		t.Fatalf("disabled centroid = %+v, want absent with no scan", got)
	}
	if got.BuiltUnder.ConfigRevision != 7 {
		t.Fatalf("built under = %+v, want the revision the decision was read at", got.BuiltUnder)
	}
}

// Centering subtracts on both sides; an absent or mismatched centroid is an exact
// no-op, which is the whole opt-out mechanism.
func TestCenterVectorSubtractsAndNoOpsWhenAbsent(t *testing.T) {
	centered := CenterVector([]float32{3, 5}, []float32{1, 2})
	if centered[0] != 2 || centered[1] != 3 {
		t.Fatalf("centered = %v, want (2,3)", centered)
	}
	input := []float32{3, 5}
	if got := CenterVector(input, nil); &got[0] != &input[0] {
		t.Fatal("an absent centroid allocated a new slice instead of being an exact no-op")
	}
	if got := CenterVector(input, []float32{1}); got[0] != 3 {
		t.Fatalf("a mismatched centroid changed the vector: %v", got)
	}
	absent := AuthorityCentroid{}
	if got := absent.Center(input); got[0] != 3 || got[1] != 5 {
		t.Fatalf("Center with an absent centroid = %v, want the input unchanged", got)
	}
}

// A second dimensionality inside one cohort is a cohort defect: the odd vector is
// skipped rather than averaged into a shorter or longer accumulator.
func TestComputeAuthorityCentroidSkipsMismatchedDimensions(t *testing.T) {
	view := authorityCentroidView(
		authorityFakeVector{id: 1, vector: []float32{2, 2}, cohort: authorityTestCohort},
		authorityFakeVector{id: 2, vector: []float32{9, 9, 9}, cohort: authorityTestCohort},
	)
	got, err := ComputeAuthorityCentroid(context.Background(), view, authorityTestCohort,
		CenteringPolicy{Enabled: true})
	if err != nil {
		t.Fatalf("ComputeAuthorityCentroid: %v", err)
	}
	if got.Vectors != 1 || got.Dimensions != 2 || got.Centroid[0] != 2 {
		t.Fatalf("centroid = %+v, want only the 2-dimensional vector averaged", got)
	}
}
