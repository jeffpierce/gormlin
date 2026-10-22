// ported from gormlin-app internal/palace/refs.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergence (contradiction 10, palace-citations.v1.md "Identity"): the quarry's
// MemoryRef{DB string; ID int64} is renamed to MemoryRef{Database string; ID
// int64} here, because this is the single reference-identity type every Palace
// contract now shares (recall, similarity, crosslink, authority) and "DB" reads
// as an abbreviation of a field that also names a whole ViewSet member. No
// other symbol, and no matching logic, changed.
//
// The vocabulary source changes at the call site, not in this file (ruling 2):
// a caller now builds knownDBs from ProjectionSource.DatabaseNames(ctx) rather
// than DBManager.ListDBs(), but buildRefPattern and ExtractMemoryRefs take the
// same map[string]bool they always did and do not know or care where it came
// from.
package palace

// citation_refs.go — explicit "<database>:<id>" reference detection in memory
// text.
//
// A memory that names another memory by ID in its own subject or content is a
// citation someone already wrote out for us: no embedding, no threshold
// tuning, no near-miss judgment call.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MemoryRef is the one reference identity every Palace contract shares
// (contradiction 10): the textual form is exactly "<database>:<id>", and this
// is its only Go form. No leaf declares a second reference type, a bare-ID
// variant, or an alternate separator.
type MemoryRef struct {
	Database string
	ID       int64
}

// buildRefPattern compiles a regexp matching "<db>:<id>" for exactly the given
// database names — never for an arbitrary "word:number" shape. Anchoring the
// left-hand side to a fixed, real vocabulary is what keeps this detector free
// of false positives without any special-casing: a clock time like "21:52"
// cannot match because "21" is not a database name; "TODO:1" cannot match
// because "TODO" is not one; a Go import path like "internal/palace:164"
// cannot match because nothing before the colon is one of the known names
// either. The only category that DOES share the literal shape (a known name
// immediately followed by ":" and digits) is a URL authority with a port,
// e.g. "https://gormlin:165/x" — that is filtered separately in
// ExtractMemoryRefs by checking what precedes the match, because a regexp
// alone can't see "two chars back".
//
// Callers must pass the palace's current vocabulary — the catalog names from
// ProjectionSource.DatabaseNames (ruling 2) — not a hardcoded guess: new
// databases get created routinely, and a hardcoded list would silently stop
// covering them.
func buildRefPattern(knownDBs []string) *regexp.Regexp {
	if len(knownDBs) == 0 {
		return nil
	}
	names := make([]string, len(knownDBs))
	copy(names, knownDBs)
	// Longest-first: defensive belt-and-suspenders in case two known names
	// share a prefix. Not strictly required — the literal ':' immediately
	// after the alternation already disambiguates "prime" from
	// "prime_handoff" (the shorter match's required ':' would land on an
	// '_' instead) — but costs nothing and removes the need to reason about
	// regexp alternation priority.
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for i, n := range names {
		names[i] = regexp.QuoteMeta(n)
	}
	return regexp.MustCompile(`\b(` + strings.Join(names, "|") + `):([0-9]+)\b`)
}

// ExtractMemoryRefs scans text for explicit "<database>:<id>" references
// against knownDBs (the caller's vocabulary) and returns each distinct
// reference once, in first-seen order. Returns nil if text is empty or
// knownDBs is empty — never panics on a nil/empty map.
func ExtractMemoryRefs(text string, knownDBs map[string]bool) []MemoryRef {
	if text == "" || len(knownDBs) == 0 {
		return nil
	}
	names := make([]string, 0, len(knownDBs))
	for n := range knownDBs {
		if n != "" {
			names = append(names, n)
		}
	}
	re := buildRefPattern(names)
	if re == nil {
		return nil
	}

	seen := make(map[MemoryRef]bool)
	var out []MemoryRef
	for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
		start := loc[0]
		// Exclude URL authorities: "https://gormlin:165" or "wss://prime:1".
		// The two characters immediately before a genuine reference are
		// never "//" in ordinary prose ("(see gormlin:165)", "gormlin:165
		// explains", start-of-string all pass); a URL scheme separator is
		// the one shape that legitimately produces "//" right before a
		// known name followed by ':' + digits.
		if start >= 2 && text[start-2:start] == "//" {
			continue
		}
		dbName := text[loc[2]:loc[3]]
		id, err := strconv.ParseInt(text[loc[4]:loc[5]], 10, 64)
		if err != nil {
			continue
		}
		ref := MemoryRef{Database: dbName, ID: id}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}
