// ported from gormlin-app internal/mcp/server/result.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from result.go for the 300-line bound along the quarry
// file's own internal boundary — the block mapping there, the text budget and
// its no-escape marshaller here. Both parts carry this header.
// divergences: none of its own; see result.go's header.
package toolface

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// clampText enforces the per-result text budget. The cut lands on a UTF-8 rune
// boundary; the appended note tells the caller what happened and how to get the
// rest, because a silent cut of a JSON payload reads as corruption rather than
// truncation. With a SpillDir configured the full result is on disk and the note
// points at it; without one the note falls back to advising a narrower query.
//
// Each W family already bounds its own result, so this is a SECOND bound, never
// the first.
func (s *Server) clampText(toolName, text string) string {
	max := s.opts.MaxResultChars
	if max <= 0 || len(text) <= max {
		return text
	}
	cut := max
	for cut > 0 && (text[cut-1]&0xC0) == 0x80 {
		cut--
	}
	for cut > 0 && text[cut-1] >= 0xC0 {
		cut--
	}
	if path := s.spill(toolName, text); path != "" {
		return text[:cut] + fmt.Sprintf(
			"\n\n[%s: result truncated — %d of %d characters shown. The COMPLETE result (pretty-printed if JSON) was saved to %s — read that file, paging with offset/limit if it is large. The file is deleted after 24 hours.]",
			s.opts.Name, cut, len(text), path,
		)
	}
	return text[:cut] + fmt.Sprintf(
		"\n\n[%s: result truncated — %d of %d characters shown. Narrow the query, lower the limit parameter, or fetch specific items by id.]",
		s.opts.Name, cut, len(text),
	)
}

// marshalNoEscape JSON-encodes v without HTML-escaping '<', '>' and '&' into
// six-byte unicode escapes — a defence meant for JSON embedded in an HTML
// <script> tag, which is not this context. json.Encoder.Encode appends a
// trailing newline json.Marshal does not; it is trimmed so the output has the
// same shape as json.Marshal's minus the escaping, matching
// tools.MarshalResult's own convention rather than inventing a second one.
func marshalNoEscape(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
