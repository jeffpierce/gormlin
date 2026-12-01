// ported from gormlin-app internal/palace/refs.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergence (contradiction 10, palace-citations.v1.md "Identity"): the quarry's
// MemoryRef{DB string; ID int64} is renamed to MemoryRef{Database string; ID
// int64} here, because this is the single reference-identity type every Palace
// contract now shares (recall, similarity, crosslink, authority) and "DB" reads
// as an abbreviation of a field that also names a whole ViewSet member.
// The left boundary also rejects database-name characters, including hyphens,
// so an unknown whole name cannot be mistaken for a known suffix (P105-005).
//
// The vocabulary source changes at the call site, not in this file (ruling 2):
// a caller builds the known vocabulary from ProjectionSource.DatabaseNames(ctx)
// rather than DBManager.ListDBs(). A per-build matcher reuses that vocabulary
// across memory texts.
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

// ExtractMemoryRefs scans text for explicit "<database>:<id>" references
// against knownDBs (the caller's vocabulary) and returns each distinct
// reference once, in first-seen order. Returns nil if text is empty or
// knownDBs is empty — never panics on a nil/empty map. A match inside a URL
// (its whitespace-delimited token contains "://") is not a reference
// (citation_url.go).
func ExtractMemoryRefs(text string, knownDBs map[string]bool) []MemoryRef {
	if text == "" || len(knownDBs) == 0 {
		return nil
	}
	names := make([]string, 0, len(knownDBs))
	for name := range knownDBs {
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for i, name := range names {
		names[i] = regexp.QuoteMeta(name)
	}
	re := regexp.MustCompile(`\b(` + strings.Join(names, "|") + `):([0-9]+)\b`)
	seen := make(map[MemoryRef]bool)
	var out []MemoryRef
	urls := citationURLTokens{text: text}
	for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
		start := loc[0]
		if start > 0 && citationDatabaseNameByte(text[start-1]) || start >= 2 && text[start-2:start] == "//" || urls.inURL(start) {
			continue
		}
		id, err := strconv.ParseInt(text[loc[4]:loc[5]], 10, 64)
		if err != nil {
			continue
		}
		ref := MemoryRef{Database: text[loc[2]:loc[3]], ID: id}
		if !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

func citationDatabaseNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
		b >= '0' && b <= '9' || b == '_' || b == '-'
}
