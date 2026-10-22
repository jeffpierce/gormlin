// ported from gormlin-app internal/palace/citation_forward_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergences: TestCitationForward_IdempotentOnEqualRevision and
// TestCitationForward_StaleRevisionLeavesStateUnchanged do not port —
// SetForward no longer takes a revision (citation_forward.go), so there is
// nothing stale or equal to test. The remaining cases port with SetForward's
// simplified signature (no revision, no CitationDelta/error return) and
// MemoryRef.DB renamed to MemoryRef.Database.
package palace

import (
	"math/rand"
	"reflect"
	"testing"
)

func TestCitationForward_InverseProperty(t *testing.T) {
	ci := newCitationIndex()
	sources := []MemoryRef{
		{Database: "gormlin", ID: 1},
		{Database: "gormlin", ID: 2},
		{Database: "prime", ID: 3},
		{Database: "prime", ID: 4},
	}
	targets := []MemoryRef{
		{Database: "gormlin", ID: 10},
		{Database: "gormlin", ID: 11},
		{Database: "prime", ID: 20},
		{Database: "prime", ID: 21},
	}
	ci.SetForward(sources[0], []MemoryRef{targets[0], targets[1]})
	assertCitationForwardInverse(t, ci)

	rng := rand.New(rand.NewSource(0x71c17a7))
	const iterations = 256
	total := 0
	for iteration := 0; iteration < iterations; iteration++ {
		calls := 1 + rng.Intn(8)
		for call := 0; call < calls; call++ {
			src := sources[rng.Intn(len(sources))]
			refCount := rng.Intn(len(sources) + len(targets) + 1)
			refs := make([]MemoryRef, refCount)
			candidates := append(append([]MemoryRef{}, sources...), targets...)
			for i := range refs {
				refs[i] = candidates[rng.Intn(len(candidates))]
			}
			ci.SetForward(src, refs)
			assertCitationForwardInverse(t, ci)
			total++
		}
	}
	t.Logf("positive control: seeded a non-empty forward posting set; inverse checked after %d randomized SetForward calls across %d iterations", total, iterations)
}

func TestCitationForward_ExcludesSelfReferences(t *testing.T) {
	ci := newCitationIndex()
	src := MemoryRef{Database: "gormlin", ID: 1}
	other := MemoryRef{Database: "prime", ID: 2}
	ci.SetForward(src, []MemoryRef{src, other, src})
	if !reflect.DeepEqual(ci.Forward(src), []MemoryRef{other}) {
		t.Fatalf("Forward = %#v, want %#v", ci.Forward(src), []MemoryRef{other})
	}
	if _, exists := ci.backlinks[src]; exists {
		t.Fatalf("self-reference created backlink key %#v", src)
	}
	t.Log("positive control: the non-self target produced a backlink")
}

func TestCitationForward_DeduplicatesFirstSeen(t *testing.T) {
	ci := newCitationIndex()
	src := MemoryRef{Database: "gormlin", ID: 1}
	refs := []MemoryRef{
		{Database: "prime", ID: 2},
		{Database: "gormlin", ID: 3},
		{Database: "prime", ID: 2},
		{Database: "prime", ID: 4},
		{Database: "gormlin", ID: 3},
	}
	want := []MemoryRef{refs[0], refs[1], refs[3]}
	ci.SetForward(src, refs)
	if got := ci.Forward(src); !reflect.DeepEqual(got, want) {
		t.Fatalf("Forward = %#v, want first-seen dedupe %#v", got, want)
	}
	if len(ci.backlinks[refs[0]]) != 1 || len(ci.backlinks[refs[1]]) != 1 || len(ci.backlinks[refs[3]]) != 1 {
		t.Fatalf("deduplicated targets have unexpected backlink multiplicity: %#v", ci.backlinks)
	}
	t.Log("positive control: three distinct targets remained in first-seen order")
}

func TestCitationForward_ReturnsCopy(t *testing.T) {
	ci := newCitationIndex()
	src := MemoryRef{Database: "gormlin", ID: 1}
	want := []MemoryRef{{Database: "prime", ID: 2}, {Database: "prime", ID: 3}}
	ci.SetForward(src, want)
	got := ci.Forward(src)
	got[0] = MemoryRef{Database: "prime", ID: 99}
	got = append(got, MemoryRef{Database: "prime", ID: 100})
	if second := ci.Forward(src); !reflect.DeepEqual(second, want) {
		t.Fatalf("second Forward = %#v after mutating first result, want %#v", second, want)
	}
	t.Log("positive control: a second read retained both original postings")
}

func TestCitationForward_ReplacesPreviousPostings(t *testing.T) {
	// Since a build-time insert has no revision to reject an out-of-order
	// write with, this proves what remains true: the most recent SetForward
	// call for one source is what Forward and the backlinks answer.
	ci := newCitationIndex()
	src := MemoryRef{Database: "gormlin", ID: 1}
	first := MemoryRef{Database: "prime", ID: 2}
	second := MemoryRef{Database: "prime", ID: 3}
	ci.SetForward(src, []MemoryRef{first})
	assertCitationForwardInverse(t, ci)
	ci.SetForward(src, []MemoryRef{second})
	assertCitationForwardInverse(t, ci)
	if got := ci.Forward(src); !reflect.DeepEqual(got, []MemoryRef{second}) {
		t.Fatalf("Forward = %#v, want %#v", got, []MemoryRef{second})
	}
	if _, stillBacklinked := ci.backlinks[first]; stillBacklinked {
		t.Fatalf("replaced target %#v still has a backlink", first)
	}
}

func assertCitationForwardInverse(t *testing.T, ci *CitationIndex) {
	t.Helper()

	ci.mu.RLock()
	defer ci.mu.RUnlock()

	want := make(map[MemoryRef]map[MemoryRef]struct{})
	for src, refs := range ci.forward {
		if len(refs) == 0 {
			t.Fatalf("forward contains empty key %#v", src)
		}
		seen := make(map[MemoryRef]struct{}, len(refs))
		for _, target := range refs {
			if target == src {
				t.Fatalf("forward contains self-reference src=%#v", src)
			}
			if _, duplicate := seen[target]; duplicate {
				t.Fatalf("forward contains duplicate src=%#v target=%#v", src, target)
			}
			seen[target] = struct{}{}
			if want[target] == nil {
				want[target] = make(map[MemoryRef]struct{})
			}
			want[target][src] = struct{}{}
		}
	}

	got := make(map[MemoryRef]map[MemoryRef]struct{}, len(ci.backlinks))
	for target, sources := range ci.backlinks {
		if len(sources) == 0 {
			t.Fatalf("backlinks contains empty key %#v", target)
		}
		got[target] = make(map[MemoryRef]struct{}, len(sources))
		for _, src := range sources {
			if _, duplicate := got[target][src]; duplicate {
				t.Fatalf("backlinks contains duplicate target=%#v src=%#v", target, src)
			}
			got[target][src] = struct{}{}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("backlinks are not the exact inverse:\nforward=%#v\nbacklinks=%#v\nwant=%#v", ci.forward, ci.backlinks, want)
	}
}
