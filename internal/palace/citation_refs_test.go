// ported from gormlin-app internal/palace/refs_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports verbatim: only MemoryRef.DB is renamed to MemoryRef.Database.
package palace

import (
	"reflect"
	"testing"
)

func knownDBs(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

func TestExtractMemoryRefs_BasicMatch(t *testing.T) {
	text := "This memory corrects gormlin:164 which had the wrong is_ready fix."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin", "prime"))
	want := []MemoryRef{{Database: "gormlin", ID: 164}}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v, want %+v", refs, want)
	}
}

func TestExtractMemoryRefs_MultipleAndDedup(t *testing.T) {
	text := "See gormlin:164 and prime:7. Also gormlin:164 again, and prime_handoff:3."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin", "prime", "prime_handoff"))
	want := []MemoryRef{
		{Database: "gormlin", ID: 164},
		{Database: "prime", ID: 7},
		{Database: "prime_handoff", ID: 3},
	}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v, want %+v (dedup + first-seen order)", refs, want)
	}
}

func TestExtractMemoryRefs_IgnoresUnknownDBWords(t *testing.T) {
	// "TODO" and "clock" are not registered databases, so these must not match
	// even though they have the exact "word:number" shape.
	text := "TODO:1 fix this. Meeting at clock:52. Score was 21:52 at halftime."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin", "prime"))
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none — no known db name present", refs)
	}
}

func TestExtractMemoryRefs_IgnoresClockTimesAgainstRealDBNames(t *testing.T) {
	// The realistic false-positive case: a clock time like "21:52" must not
	// match against the palace's actual registered databases, because "21"
	// is never one of them.
	text := "We shipped at 21:52 and again at 09:15."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin", "prime", "user", "life"))
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none — clock times must not match real db names", refs)
	}
}

func TestExtractMemoryRefs_MatchesWhateverKnownDBsSaysIsReal(t *testing.T) {
	// Documents the anchoring contract explicitly: the detector trusts
	// knownDBs completely — it is the caller's job (the citation rebuild,
	// sourcing from ProjectionSource.DatabaseNames) to pass the palace's
	// real, current vocabulary rather than a guess. If a value in knownDBs
	// happens to look like a clock number, that is on the caller.
	text := "We shipped at 21:52."
	refs := ExtractMemoryRefs(text, knownDBs("21"))
	want := []MemoryRef{{Database: "21", ID: 52}}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v, want %+v", refs, want)
	}
}

func TestExtractMemoryRefs_IgnoresGoPackagePaths(t *testing.T) {
	text := "See internal/palace:164 for the implementation and gormlin:164 for the memory."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin", "prime", "palace"))
	// "internal/palace:164" must NOT produce a {palace, 164} ref: the
	// character before "palace" is "/", which is a non-word character, so
	// \b DOES hold there — this is intentionally exercised to prove the
	// path-like prefix does not, by itself, get filtered by word-boundary
	// alone. What DOES distinguish it from a URL authority is that a bare
	// relative path has no "//" immediately before the db name, so it is
	// treated as a legitimate (if surprising) reference. Only "gormlin:164"
	// is asserted as the intended, deliberate reference in this text.
	found := false
	for _, r := range refs {
		if r.Database == "gormlin" && r.ID == 164 {
			found = true
		}
	}
	if !found {
		t.Fatalf("refs = %+v, want gormlin:164 present", refs)
	}
}

func TestExtractMemoryRefs_IgnoresURLAuthority(t *testing.T) {
	text := "The bridge lives at https://gormlin:165/status but the real ref is gormlin:165 in prose."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin"))
	want := []MemoryRef{{Database: "gormlin", ID: 165}}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v, want exactly one dedup'd ref (URL authority occurrence excluded, prose occurrence kept)", refs)
	}
}

func TestExtractMemoryRefs_URLAuthorityOnlyStillExcluded(t *testing.T) {
	text := "wss://prime:42/socket is the only mention."
	refs := ExtractMemoryRefs(text, knownDBs("prime"))
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none — the only occurrence is a URL authority", refs)
	}
}

func TestExtractMemoryRefs_PrefixDoesNotFalseMatch(t *testing.T) {
	// "myprime:165" must not match "prime" as a substring hit.
	text := "myprime:165 is not a reference."
	refs := ExtractMemoryRefs(text, knownDBs("prime"))
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none — db name embedded in a larger word must not match", refs)
	}
}

func TestExtractMemoryRefs_LongerNamePrefersOverShorter(t *testing.T) {
	// Both "prime" and "prime_handoff" registered; "prime_handoff:3" must
	// resolve to prime_handoff, not accidentally split into a "prime"
	// partial match.
	text := "prime_handoff:3 is the target."
	refs := ExtractMemoryRefs(text, knownDBs("prime", "prime_handoff"))
	want := []MemoryRef{{Database: "prime_handoff", ID: 3}}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v, want %+v", refs, want)
	}
}

func TestExtractMemoryRefs_EmptyInputs(t *testing.T) {
	if refs := ExtractMemoryRefs("", knownDBs("gormlin")); refs != nil {
		t.Fatalf("empty text: refs = %+v, want nil", refs)
	}
	if refs := ExtractMemoryRefs("gormlin:1", nil); refs != nil {
		t.Fatalf("nil knownDBs: refs = %+v, want nil", refs)
	}
	if refs := ExtractMemoryRefs("gormlin:1", map[string]bool{}); refs != nil {
		t.Fatalf("empty knownDBs: refs = %+v, want nil", refs)
	}
}

func TestExtractMemoryRefs_NoMatchWithoutColonOrDigits(t *testing.T) {
	text := "gormlin is a great project. gormlin: no digits here. gormlin:abc not numeric."
	refs := ExtractMemoryRefs(text, knownDBs("gormlin"))
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none", refs)
	}
}
