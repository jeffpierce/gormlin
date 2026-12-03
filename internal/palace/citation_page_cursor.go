package palace

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	citationCursorMaxBytes = 4096
	citationCursorVersion  = 3
)

type citationPageKey struct {
	Group   int
	Source  MemoryRef
	Ordinal int // forward preserves subject-before-content order
	Target  MemoryRef
	Extra   bool
}

func compareCitationKey(a, b citationPageKey) int {
	return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Source.Database, b.Source.Database),
		cmp.Compare(a.Source.ID, b.Source.ID), cmp.Compare(a.Ordinal, b.Ordinal),
		cmp.Compare(a.Target.Database, b.Target.Database), cmp.Compare(a.Target.ID, b.Target.ID),
		cmp.Compare(boolOrder(a.Extra), boolOrder(b.Extra)))
}

func boolOrder(v bool) int {
	if v {
		return 1
	}
	return 0
}

type citationCursor struct {
	Version    int
	QueryStamp string
	DataStamp  string
	After      citationPageKey
}

func parseCitationCursor(input string) (citationCursor, error) {
	if input == "" {
		return citationCursor{}, nil
	}
	if len(input) > citationCursorMaxBytes {
		return citationCursor{}, citationCursorInvalid()
	}
	raw, err := base64.RawURLEncoding.DecodeString(input)
	var cursor citationCursor
	if err != nil || json.Unmarshal(raw, &cursor) != nil ||
		cursor.Version != citationCursorVersion || !validCitationStamp(cursor.QueryStamp) || !validCitationStamp(cursor.DataStamp) ||
		cursor.After.Source.ID < 1 || cursor.After.Target.ID < 1 {
		return citationCursor{}, citationCursorInvalid()
	}
	return cursor, nil
}

func validCitationStamp(stamp string) bool {
	if len(stamp) != sha256.Size*2 {
		return false
	}
	var decoded [sha256.Size]byte
	_, err := hex.Decode(decoded[:], []byte(stamp))
	return err == nil
}

func citationCursorInvalid() error {
	return projectionRefused("The Palace citation cursor is invalid for this query. Start again without a cursor.", "citation_cursor_invalid")
}

func citationCursorStale() error {
	return projectionError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction,
		"The Palace citation projection changed after the cursor was issued. Start again without a cursor.", "citation_cursor_stale")
}

func citationPageQueryStamp(q seam.PalaceCitationsQuery, scope []string) string {
	// Bind the interpretation, not the page size. Reordered input scope is
	// identical once normalized. The cursor grants no access to any view.
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(struct {
		Action, Database string
		MemoryID         int64
		IncludeArchived  bool
		Scope            []string
	}{q.Action, q.Database, q.MemoryID, q.IncludeArchived, scope})
	return hex.EncodeToString(h.Sum(nil))
}

func citationPageDataStamp(vocabulary []string, generations []Generation, crossRevision *uint64) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	// Catalog changes can change which references are recognized even when
	// none of the requested databases' generations have changed.
	_ = enc.Encode(vocabulary)
	_ = enc.Encode(generations)
	_ = enc.Encode(crossRevision)
	return hex.EncodeToString(h.Sum(nil))
}

// citationPage keeps at most limit+1 qualifying keys regardless of the order
// the authority yields them. The lookahead detects the last page; counts
// describe the full snapshot, not the returned subset.
type citationPage struct {
	cursor     citationCursor
	queryStamp string
	dataStamp  string
	limit      int
	keys       []citationPageKey
}

func (p *citationPage) add(key citationPageKey) {
	if p.cursor.Version != 0 && compareCitationKey(key, p.cursor.After) <= 0 {
		return
	}
	at := sort.Search(len(p.keys), func(i int) bool { return compareCitationKey(p.keys[i], key) >= 0 })
	if at >= p.limit+1 {
		return
	}
	if at < len(p.keys) && compareCitationKey(p.keys[at], key) == 0 {
		return
	}
	if len(p.keys) <= p.limit {
		p.keys = append(p.keys, citationPageKey{})
	}
	copy(p.keys[at+1:], p.keys[at:])
	p.keys[at] = key
}

func (p *citationPage) finish() ([]citationPageKey, string) {
	if len(p.keys) <= p.limit {
		return p.keys, ""
	}
	raw, _ := json.Marshal(citationCursor{Version: citationCursorVersion, QueryStamp: p.queryStamp, DataStamp: p.dataStamp, After: p.keys[p.limit-1]})
	return p.keys[:p.limit], base64.RawURLEncoding.EncodeToString(raw)
}
