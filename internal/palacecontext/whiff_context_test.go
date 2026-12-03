package palacecontext

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func hitsOf(refs ...string) []palace.WhiffRenderedHit {
	var out []palace.WhiffRenderedHit
	for _, ref := range refs {
		db, idText, _ := strings.Cut(ref, ":")
		id, _ := strconv.ParseInt(idText, 10, 64)
		out = append(out, palace.WhiffRenderedHit{Database: db, MemoryID: id})
	}
	return out
}

func refsOf(hits []palace.WhiffRenderedHit) string {
	var refs []string
	for _, hit := range hits {
		refs = append(refs, hit.Database+":"+strconv.FormatInt(hit.MemoryID, 10))
	}
	return strings.Join(refs, ",")
}

// The previous turn has its own fixed share (w2ctx review C3): own hits keep
// every slot, duplicates are not repeated, the share is whiffContextMaxHits
// however many slots the own query left empty (no lending), and at most
// WhiffSecondaryMaxHits of the share come from sessions/handoff.
func TestContextOnlyHitsHaveTheirOwnFixedShare(t *testing.T) {
	own := hitsOf("p:1", "p:2", "p:3", "p:4", "p:5")
	extra := hitsOf("p:1", "s:1", "s:2", "j:1", "j:2", "j:3", "j:4")
	var stats contextWhiff
	if got := refsOf(contextOnlyHits(own, extra, []string{"s"}, &stats)); got != "s:1,j:1,j:2" || stats.alreadyShown != 1 || stats.droppedShare != 3 {
		t.Fatalf("added = %s, stats = %+v", got, stats)
	}
	// One own hit leaves four own slots empty; adedb8f64 lent them (5 added).
	if got := refsOf(contextOnlyHits(hitsOf("p:1"), extra, nil, &contextWhiff{})); got != "s:1,s:2,j:1" {
		t.Fatalf("empty own slots were lent to the previous turn: %s", got)
	}
	// Own's sessions hit does not use up the previous turn's secondary room.
	if got := refsOf(contextOnlyHits(hitsOf("s:9"), hitsOf("s:1", "s:2", "j:1"), []string{"s"}, &contextWhiff{})); got != "s:1,j:1" {
		t.Fatalf("secondary share: %s", got)
	}
}
func TestPreviousTurnQueryTextBounded(t *testing.T) {
	if (seam.PalacePreviousTurn{}).QueryText() != "" {
		t.Fatal("first turn must add no query")
	}
	long := strings.Repeat("é", 5000)
	text := seam.PalacePreviousTurn{User: long, Assistant: "ask " + long + " options end"}.QueryText()
	if len(text) > seam.PalacePreviousTurnMaxBytes || !utf8.ValidString(text) || !strings.HasSuffix(text, "options end") ||
		!strings.HasPrefix(text, "é") {
		t.Fatalf("query text not bounded on runes: len=%d", len(text))
	}
}
