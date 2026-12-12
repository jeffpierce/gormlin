package dom

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AccessibilityExtraction is the whole native browser accessibility tree in
// one read: every exposed node, names and descriptions unclipped. It is bounded by
// ExtractContentCapBytes over the encoded nodes and ExtractWalkBudget over the
// parse; either refusal is an *ExtractError with the measurement.
type AccessibilityExtraction struct {
	Context               seam.BrowserReadContext `json:"execution_context"`
	URL                   string                  `json:"url"`
	Title                 string                  `json:"title"`
	Nodes                 []AccessibilityNode     `json:"nodes"`
	Source                string                  `json:"source,omitempty"`
	IgnoredNodesAvailable bool                    `json:"ignored_nodes_available"`
	IgnoredNodesCause     string                  `json:"ignored_nodes_cause,omitempty"`
	UnavailableRoles      map[string]string       `json:"unavailable_roles,omitempty"`
	NodeCount             int                     `json:"node_count"`
	ContentBytes          int64                   `json:"content_bytes"`
	RawBytes              int                     `json:"raw_bytes"`
	ParseMS               int64                   `json:"parse_ms"`
	TakenAt               time.Time               `json:"taken_at"`
}

// ParseAccessibilityFull parses the raw nodes envelope returned by the CEF
// host's platform accessibility read. selector must be empty because the
// platform reader returns a full browser tree rather than a scoped subtree.
func ParseAccessibilityFull(ctx context.Context, raw []byte, readContext seam.BrowserReadContext, url, title, selector string) (AccessibilityExtraction, error) {
	started := time.Now()
	result, err := parseAccessibilityFull(raw, readContext, url, title, selector, started)
	if err != nil {
		logExtractRefusal(ctx, "accessibility", selector, err, started)
		return AccessibilityExtraction{}, err
	}
	// DEBUG: the calling tool owns the call's one INFO and carries these facts.
	slog.DebugContext(ctx, "browser extraction completed", "module", "browser", "kind", "accessibility",
		"node_count", result.NodeCount, "content_bytes", result.ContentBytes, "raw_bytes", result.RawBytes,
		"parse_ms", result.ParseMS, "browser_id", readContext.BrowserID, "context_id", readContext.ContextID)
	return result, nil
}

func parseAccessibilityFull(raw []byte, context seam.BrowserReadContext, url, title, selector string, started time.Time) (AccessibilityExtraction, error) {
	if strings.TrimSpace(selector) != "" {
		return AccessibilityExtraction{}, &ExtractError{Code: ExtractSelectorUnsupported, Kind: "accessibility", Stage: "request"}
	}
	if !context.Valid() {
		return AccessibilityExtraction{}, &NativeReadError{Code: "result_type", cause: axShapeError{"invalid native execution context"}}
	}
	if len(raw) == 0 {
		return AccessibilityExtraction{}, &NativeReadError{Code: "result_type", cause: axShapeError{"empty accessibility tree result"}}
	}
	sources, total, found, decodeErr := decodeAXNodes(raw, math.MaxInt)
	if decodeErr != nil || !found {
		if decodeErr == nil {
			decodeErr = errors.New("accessibility tree result has no nodes array")
		}
		return AccessibilityExtraction{}, &NativeReadError{Code: "result_type", cause: axShapeError{describeAXDecodeError(decodeErr, len(raw))}}
	}
	url, _ = clip(url, nativeMaxURL)
	title, _ = clip(title, nativeMaxTitle)
	out := AccessibilityExtraction{Context: context, URL: url, Title: title, NodeCount: total, RawBytes: len(raw),
		Source: "platform_accessibility", IgnoredNodesAvailable: true,
		Nodes: make([]AccessibilityNode, 0, len(sources))}
	over := false
	for i, source := range sources {
		if i&255 == 0 && time.Since(started) > ExtractWalkBudget {
			return AccessibilityExtraction{}, &ExtractError{Code: ExtractTimeBudget, Kind: "accessibility", Stage: "parse",
				MeasuredBytes: out.ContentBytes, BudgetMS: ExtractWalkBudget.Milliseconds(), VisitedNodes: i,
				DocumentElements: total, WalkMS: time.Since(started).Milliseconds()}
		}
		if source.ID == "" {
			return AccessibilityExtraction{}, &NativeReadError{Code: "result_type", cause: axShapeError{"accessibility node lacks identity"}}
		}
		node := accessibilityNode(source)
		node.Name, node.Description = axValueString(source.Name.Value), axValueString(source.Description.Value)
		node.TextClipped = false
		out.ContentBytes += int64(encodedNodeBytes(node))
		if out.ContentBytes > ExtractContentCapBytes {
			over = true // keep measuring; the refusal names the whole size
		}
		if !over {
			out.Nodes = append(out.Nodes, node)
		}
	}
	out.ParseMS = time.Since(started).Milliseconds()
	if over {
		return AccessibilityExtraction{}, &ExtractError{Code: ExtractSizeLimit, Kind: "accessibility", Stage: "parse",
			MeasuredBytes: out.ContentBytes, MeasuredComplete: true, CapBytes: ExtractContentCapBytes,
			VisitedNodes: total, DocumentElements: total, WalkMS: out.ParseMS}
	}
	out.TakenAt = time.Now().UTC()
	return out, nil
}
