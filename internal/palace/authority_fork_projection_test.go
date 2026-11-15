package palace

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestForkProjectionMatchesCanonicalHeads(t *testing.T) {
	n := func(id string) NodeRef { return supersessionHeadTestNode(id) }
	e := func(from, to string) ClassedSemanticEdge {
		return supersessionHeadTestEdge(n(from), n(to), EdgeClassSemantic, false)
	}
	cases := []struct {
		name   string
		edges  []ClassedSemanticEdge
		cycles int
	}{
		{"chain", []ClassedSemanticEdge{e("b", "a"), e("c", "b")}, 0},
		{"extended", []ClassedSemanticEdge{e("b", "a"), e("c", "a"), e("d", "b")}, 0},
		{"indirect", []ClassedSemanticEdge{e("b", "a"), e("c", "b"), e("d", "b")}, 0},
		{"reconverged", []ClassedSemanticEdge{e("b", "a"), e("c", "a"), e("d", "b"), e("d", "c")}, 0},
		{"duplicate", []ClassedSemanticEdge{e("b", "a"), e("b", "a")}, 0},
		{"closed cycle", []ClassedSemanticEdge{e("b", "a"), e("a", "b")}, 1},
		{"cycle with exits", []ClassedSemanticEdge{e("b", "a"), e("a", "b"), e("c", "a"), e("d", "b")}, 1},
		{"cycle with one exit", []ClassedSemanticEdge{e("b", "a"), e("a", "b"), e("c", "a")}, 1},
		{"self loop", []ClassedSemanticEdge{e("a", "a"), e("b", "a")}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, cycles, err := projectSupersessionForks(context.Background(), tc.edges, nil)
			if err != nil || cycles != tc.cycles {
				t.Fatalf("projection cycles=%d err=%v", cycles, err)
			}
			bySubject := map[NodeRef][]NodeRef{}
			for _, receipt := range got {
				subject, _ := receipt.SubjectNode()
				bySubject[subject] = receipt.Nodes
			}
			for _, edge := range tc.edges {
				want := SortForkHeads(ResolveCanonicalHeads(edge.To, tc.edges))
				if len(want) < 2 {
					if _, exists := bySubject[edge.To]; exists {
						t.Fatalf("nonfork %v was presented", edge.To)
					}
					continue
				}
				if !reflect.DeepEqual(bySubject[edge.To], want) {
					t.Fatalf("%v: got %v, want %v", edge.To, bySubject[edge.To], want)
				}
			}
		})
	}
}

func TestForkProjectionCancellationAndBound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	edges := []ClassedSemanticEdge{supersessionHeadTestEdge(supersessionHeadTestNode("b"), supersessionHeadTestNode("a"), EdgeClassSemantic, false)}
	if _, _, err := projectSupersessionForks(ctx, edges, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if _, _, err := projectSupersessionForks(context.Background(), edges, &forkBudget{entries: 1, bytes: 1}); err == nil || errorCause(err) != CauseProjectionBoundExceeded {
		t.Fatalf("bound: %v", err)
	}
}

func TestMaintenanceForkCompleteness(t *testing.T) {
	for _, tc := range []struct {
		skipped, cycles int
		complete        bool
	}{{0, 0, true}, {1, 0, false}, {0, 1, false}, {2, 3, false}} {
		out := maintenanceAuthorityFindings(authorityBuilt{skippedRows: tc.skipped, forkCycles: tc.cycles}, 0, 10)
		if out.ForkHeadsComplete != tc.complete || out.ForkHeadCycles != tc.cycles || out.ForkHeadSkippedSourceRows != tc.skipped {
			t.Fatalf("completeness: %+v", out)
		}
	}
}

type forkRowsView struct {
	View
	rows []Edge
}

func (v forkRowsView) EachEdge(ctx context.Context, fn func(Edge) bool) error {
	for _, row := range v.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !fn(row) {
			break
		}
	}
	return nil
}

func TestAuthorityProjectionReportsSkippedRowsAndCycles(t *testing.T) {
	f := newMaintenanceFixture(t)
	view, err := f.store.AcquireView(f.ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	now := time.Now().UTC()
	row := func(from, to int64) Edge {
		return Edge{SourceID: from, TargetID: to, RelationType: RelationSupersedes, Class: EdgeClassSemantic, Strength: 1, CreatedAt: now}
	}
	malformed := row(3, 4)
	malformed.CreatedAt = time.Time{}
	wrapped := forkRowsView{View: view, rows: []Edge{row(1, 2), row(2, 1), malformed}}
	var got authorityBuilt
	_, err = f.service.authority.rebuildHeldWithinLimits(f.ctx, wrapped, func(b *authorityBuilt) error { got = *b; return nil }, ProjectionMaxEntries, ProjectionMaxRetainedBytes)
	if err != nil {
		t.Fatal(err)
	}
	findings := maintenanceAuthorityFindings(got, 0, 10)
	if findings.ForkHeadsComplete || findings.ForkHeadCycles != 1 || findings.ForkHeadSkippedSourceRows != 1 {
		t.Fatalf("skipped/cycle qualification = %+v", findings)
	}
}

func TestAuthorityProjectionForkBoundIsNotPartialSuccess(t *testing.T) {
	f := newMaintenanceFixture(t)
	old, newer := f.memory("old", "a"), f.memory("new", "b")
	f.link(newer, old, RelationSupersedes)
	view, err := f.store.AcquireView(f.ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	projection := f.service.authority
	// The retained claim baseline fits, but the graph and its intermediate
	// component sets cannot fit in the deliberately small remaining budget.
	if _, err = projection.rebuildHeldWithinLimits(f.ctx, view, nil, 100, 400); err == nil || errorCause(err) != CauseProjectionBoundExceeded {
		t.Fatalf("bound: %v", err)
	}
	_, state, _ := projection.Stamp("main")
	if state == ProjectionReady {
		t.Fatal("partial authority projection was published as ready")
	}
}

func TestMaintenanceAuditReturnsTerminalForkHeads(t *testing.T) {
	f := newMaintenanceFixture(t)
	a, b, c, d := f.memory("a", "a"), f.memory("b", "b"), f.memory("c", "c"), f.memory("d", "d")
	f.link(b, a, RelationSupersedes)
	f.link(c, a, RelationSupersedes)
	f.link(d, b, RelationSupersedes)
	audit := f.audit()
	if !audit.Authority.ForkHeadsComplete || audit.Authority.ForkHeadTotal != 1 || len(audit.Authority.ForkHeads) != 1 {
		t.Fatalf("fork audit: %+v", audit.Authority)
	}
	receipt := audit.Authority.ForkHeads[0]
	if receipt.Subject == nil || receipt.Subject.StableID != fmt.Sprint(a) || len(receipt.Nodes) != 2 ||
		receipt.Nodes[0].StableID != fmt.Sprint(c) || receipt.Nodes[1].StableID != fmt.Sprint(d) {
		t.Fatalf("terminal fork heads: %+v", receipt)
	}
}
