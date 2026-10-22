// ported from gormlin-app internal/palace/citation_resolve_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports verbatim: ResolveRefs' signature is unchanged, only MemoryRef.DB is
// renamed to MemoryRef.Database.
package palace

import (
	"reflect"
	"testing"
)

func TestCitationResolveIgnoresUnknownDBURLAuthorityAndClock(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 99}
	knownDBs := map[string]bool{"gormlin": true}

	got := ResolveRefs(
		src,
		"gormlin:1 unknown:2 https://gormlin:165 21:52",
		"",
		knownDBs,
		func(ref MemoryRef) bool { return ref == (MemoryRef{Database: "gormlin", ID: 1}) },
	)
	want := ResolvedRefs{
		Source:   src,
		Resolved: []MemoryRef{{Database: "gormlin", ID: 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveRefs() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: known gormlin:1 resolved; unknown DB, URL authority, and clock time were excluded")
}

func TestCitationResolveCountsAndExcludesSelfReference(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 7}
	got := ResolveRefs(
		src,
		"gormlin:7",
		"gormlin:8",
		map[string]bool{"gormlin": true},
		func(MemoryRef) bool { return true },
	)
	want := ResolvedRefs{
		Source:   src,
		Resolved: []MemoryRef{{Database: "gormlin", ID: 8}},
		SelfRefs: 1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveRefs() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: non-self gormlin:8 remained resolved while self gormlin:7 was counted and excluded")
}

func TestCitationResolveSplitsResolvedAndDangling(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 1}
	got := ResolveRefs(
		src,
		"gormlin:2",
		"gormlin:3",
		map[string]bool{"gormlin": true},
		func(ref MemoryRef) bool { return ref.ID == 2 },
	)
	want := ResolvedRefs{
		Source:   src,
		Resolved: []MemoryRef{{Database: "gormlin", ID: 2}},
		Dangling: []MemoryRef{{Database: "gormlin", ID: 3}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveRefs() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: exists(gormlin:2) resolved; exists(gormlin:3) false produced one dangling ref")
}

func TestCitationResolveDeduplicatesSubjectAndContent(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 99}
	got := ResolveRefs(
		src,
		"gormlin:2 gormlin:4",
		"gormlin:2 gormlin:5",
		map[string]bool{"gormlin": true},
		func(MemoryRef) bool { return true },
	)
	want := ResolvedRefs{
		Source: src,
		Resolved: []MemoryRef{
			{Database: "gormlin", ID: 2},
			{Database: "gormlin", ID: 4},
			{Database: "gormlin", ID: 5},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveRefs() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: subject refs gormlin:2 and gormlin:4 preceded content-only gormlin:5; duplicate gormlin:2 counted once")
}

func TestCitationResolveFindsSubjectOnlyAndContentOnlyRefs(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 99}
	knownDBs := map[string]bool{"gormlin": true}
	exists := func(MemoryRef) bool { return true }

	subjectOnly := ResolveRefs(src, "gormlin:2", "", knownDBs, exists)
	contentOnly := ResolveRefs(src, "", "gormlin:3", knownDBs, exists)
	wantSubject := ResolvedRefs{
		Source:   src,
		Resolved: []MemoryRef{{Database: "gormlin", ID: 2}},
	}
	wantContent := ResolvedRefs{
		Source:   src,
		Resolved: []MemoryRef{{Database: "gormlin", ID: 3}},
	}
	if !reflect.DeepEqual(subjectOnly, wantSubject) {
		t.Fatalf("subject-only ResolveRefs() = %#v, want %#v", subjectOnly, wantSubject)
	}
	if !reflect.DeepEqual(contentOnly, wantContent) {
		t.Fatalf("content-only ResolveRefs() = %#v, want %#v", contentOnly, wantContent)
	}
	t.Logf("positive control: subject-only gormlin:2 and content-only gormlin:3 were both resolved")
}

func TestCitationResolveNilExistsTreatsRefsAsDangling(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 99}
	knownDBs := map[string]bool{"gormlin": true}

	got := ResolveRefs(src, "gormlin:2", "", knownDBs, nil)
	want := ResolvedRefs{
		Source:   src,
		Dangling: []MemoryRef{{Database: "gormlin", ID: 2}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nil-exists ResolveRefs() = %#v, want %#v", got, want)
	}

	resolved := ResolveRefs(src, "gormlin:2", "", knownDBs, func(MemoryRef) bool { return true })
	if !reflect.DeepEqual(resolved.Resolved, []MemoryRef{{Database: "gormlin", ID: 2}}) {
		t.Fatalf("positive exists control = %#v, want resolved gormlin:2", resolved)
	}
	t.Logf("positive control: the same known ref resolved when exists returned true")
}

func TestCitationResolveEmptyInputs(t *testing.T) {
	src := MemoryRef{Database: "gormlin", ID: 99}
	got := ResolveRefs(src, "", "", nil, nil)
	want := ResolvedRefs{Source: src}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty ResolveRefs() = %#v, want %#v", got, want)
	}

	positive := ResolveRefs(
		src,
		"gormlin:1",
		"",
		map[string]bool{"gormlin": true},
		func(MemoryRef) bool { return true },
	)
	if !reflect.DeepEqual(positive.Resolved, []MemoryRef{{Database: "gormlin", ID: 1}}) {
		t.Fatalf("positive non-empty control = %#v, want resolved gormlin:1", positive)
	}
	t.Logf("positive control: non-empty known input resolved gormlin:1 after the empty-input case")
}
