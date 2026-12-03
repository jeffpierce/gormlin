package message

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type attributedSpan struct {
	start, end int
	fields     map[string]json.RawMessage
}

// attributedSourceSpans indexes canonical JSON objects without changing their
// bytes. Only objects in removed_source_data can supply attribution.
func attributedSourceSpans(source string) ([]attributedSpan, error) {
	d := json.NewDecoder(strings.NewReader(source))
	var spans []attributedSpan
	var walk func(bool) error
	walk = func(inSource bool) error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			start := int(d.InputOffset()) - 1
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				if err = walk(inSource || key == "removed_source_data"); err != nil {
					return err
				}
			}
			if _, err = d.Token(); err != nil {
				return err
			}
			end := int(d.InputOffset())
			if inSource {
				var fields map[string]json.RawMessage
				if err = json.Unmarshal([]byte(source[start:end]), &fields); err != nil {
					return err
				}
				if fields["input_author"] != nil || (fields["author"] != nil && fields["text"] != nil && fields["type"] != nil) {
					spans = append(spans, attributedSpan{start, end, fields})
				}
			}
		case '[':
			for d.More() {
				if err = walk(inSource); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		default:
			return fmt.Errorf("unexpected JSON delimiter %q", delim)
		}
		return nil
	}
	if err := walk(false); err != nil {
		return nil, fmt.Errorf("attributed source: %w", err)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	return spans, nil
}

// attributedChunkText repeats attribution before each intersected row and
// block. This also covers the first fragment when canonical JSON places a row's
// metadata after its data, as well as fragments that begin inside a block.
func attributedChunkText(source string, offset, end int, spans []attributedSpan) string {
	var b strings.Builder
	pos := offset
	for _, span := range spans {
		if span.end <= offset || span.start >= end {
			continue
		}
		at := max(offset, span.start)
		if at > pos {
			b.WriteString(source[pos:at])
			pos = at
		}
		fields := map[string]json.RawMessage{}
		for _, key := range []string{"at", "input_author", "author"} {
			if value := span.fields[key]; value != nil {
				fields[key] = value
			}
		}
		// A block continuation needs its enclosing row even if that row's
		// header appeared earlier in the same chunk.
		if fields["author"] != nil {
			for _, row := range spans {
				if row.fields["input_author"] != nil && row.start <= span.start && row.end >= span.end {
					fields["input_author"] = row.fields["input_author"]
					if row.fields["at"] != nil {
						fields["at"] = row.fields["at"]
					}
					break
				}
			}
		}
		header, _ := json.Marshal(fields)
		b.WriteString("\nATTRIBUTION (source fragment): ")
		b.Write(header)
		b.WriteByte('\n')
	}
	b.WriteString(source[pos:end])
	return b.String()
}

// nextAttributedSummaryChunk fits a v2 request including repeated attribution.
// consumed indexes canonical source bytes, never the added headers.
func nextAttributedSummaryChunk(base seam.DispatchRequest, previous, source string, offset int, limit, outputTokens int64) (seam.DispatchRequest, int, int64, error) {
	if limit <= 0 || offset < 0 || offset >= len(source) || !utf8.RuneStart(source[offset]) {
		return seam.DispatchRequest{}, 0, 0, errContextSummaryNoSpace
	}
	spans, err := attributedSourceSpans(source)
	if err != nil {
		return seam.DispatchRequest{}, 0, 0, err
	}
	low, high, best := offset+1, len(source), offset
	for low <= high {
		middle := low + (high-low)/2
		cut := middle
		for cut < len(source) && cut > offset && !utf8.RuneStart(source[cut]) {
			cut--
		}
		candidate := contextSummaryRequest(base, contextplan.SourceViewAttributed, previous, attributedChunkText(source, offset, cut, spans), outputTokens)
		if contextplan.Estimate(candidate) <= limit {
			best = max(best, cut)
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	if best == offset {
		return seam.DispatchRequest{}, 0, 0, fmt.Errorf("%w: attributed source header or next rune exceeds input budget %d", errContextSummaryFraming, limit)
	}
	req := contextSummaryRequest(base, contextplan.SourceViewAttributed, previous, attributedChunkText(source, offset, best, spans), outputTokens)
	return req, best - offset, contextplan.Estimate(req), nil
}
