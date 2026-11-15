package toolload

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SearchToolName is the host-owned meta-tool. It is not a registry tool and
// not a Gormlin face tool (DESIGN 6.7: a provider-owned search definition).
const SearchToolName = "tool_search"

const (
	defaultLimit = 5
	maxLimit     = 16
	selectPrefix = "select:"
)

// SearchDefinition describes the tools admitted eagerly for this operation.
func SearchDefinition(eager []string) seam.ToolDefinition {
	names := append(append([]string(nil), eager...), SearchToolName)
	sort.Strings(names)
	return seam.ToolDefinition{
		Name: SearchToolName,
		Description: "Load deferred Gormlin tools. Initially loaded tools: " + strings.Join(names, ", ") + ". " +
			"Other admitted tools can be loaded here. query is keywords matched against tool names, " +
			"descriptions and argument names (for example \"browser screenshot\"), or \"select:name1,name2\" to load exact tools. " +
			"Matching tools are loaded for the rest of the turn.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Keywords, or select:name1,name2 for exact tool names."},"limit":{"type":"integer","minimum":1,"maximum":16,"description":"Most tools to load (default 5)."}},"required":["query"]}`),
	}
}

// Outcome is one tool_search call's decision.
type Outcome struct {
	Matched []string // tools now loaded, in result order
	Missing []string // select: names that are not deferred tools
	Query   string
	Limit   int
}

var nonWord = regexp.MustCompile(`[^a-z0-9_]+`)

// Search resolves one tool_search call and marks the matches loaded. A bad
// call fails with the cause named; a call that matches nothing is not an error
// but reports Matched empty so the receipt and the model both see it.
func (s *Set) Search(arguments json.RawMessage) (Outcome, error) {
	var args struct {
		Query string `json:"query"`
		Limit *int   `json:"limit"`
	}
	dec := json.NewDecoder(bytes.NewReader(arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return Outcome{}, fmt.Errorf("tool_search arguments must be {\"query\": string, \"limit\"?: integer}: %w", err)
	}
	out := Outcome{Query: strings.TrimSpace(args.Query), Limit: defaultLimit}
	if out.Query == "" {
		return out, fmt.Errorf("tool_search query is empty; give keywords or select:name1,name2")
	}
	if args.Limit != nil {
		if *args.Limit < 1 || *args.Limit > maxLimit {
			return out, fmt.Errorf("tool_search limit %d is outside 1..%d", *args.Limit, maxLimit)
		}
		out.Limit = *args.Limit
	}
	if rest, ok := strings.CutPrefix(out.Query, selectPrefix); ok {
		for _, name := range strings.Split(rest, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, deferred := s.deferred[name]; deferred {
				out.Matched = append(out.Matched, name)
			} else {
				out.Missing = append(out.Missing, name)
			}
		}
		if len(out.Matched) > out.Limit {
			out.Matched = out.Matched[:out.Limit]
		}
	} else {
		out.Matched = s.rank(out.Query, out.Limit)
	}
	s.markLoaded(out.Matched)
	return out, nil
}

// rank scores each deferred tool: a keyword in the name counts most, then the
// description, then the argument names and enum values in the schema.
func (s *Set) rank(query string, limit int) []string {
	terms := nonWord.Split(strings.ToLower(query), -1)
	type scored struct {
		name  string
		score int
	}
	var hits []scored
	for name, e := range s.deferred {
		score := 0
		for _, term := range terms {
			if term == "" {
				continue
			}
			if strings.Contains(e.name, term) {
				score += 10
			}
			if strings.Contains(e.describe, term) {
				score += 3
			}
			if strings.Contains(e.schema, term) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{name, score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].name < hits[j].name
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = h.name
	}
	return names
}

// Result renders the outcome as the canonical tool result: one tool_reference
// block per loaded tool, or a text block saying what was not found and what
// can be loaded.
func (s *Set) Result(callID string, out Outcome) seam.ToolResult {
	if len(out.Matched) == 0 {
		msg := fmt.Sprintf("No deferred tool matched %q.", out.Query)
		if len(out.Missing) > 0 {
			msg = fmt.Sprintf("Not deferred tools: %s.", strings.Join(out.Missing, ", "))
		}
		msg += " Deferred tools you can load: " + strings.Join(s.DeferredNames(), ", ") + "."
		return seam.ToolResult{ToolCallID: seam.OpaqueID(callID), Content: seam.TextContent(msg)}
	}
	blocks := make([]seam.ContentBlock, 0, len(out.Matched))
	for _, name := range out.Matched {
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockToolReference, Text: name})
	}
	return seam.ToolResult{ToolCallID: seam.OpaqueID(callID), Content: seam.Content{Blocks: blocks}}
}
