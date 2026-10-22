package dom

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	axMaxNodes = 2000
	// axMaxNodeText bounds one node's name or description. A raw .txt or JSON
	// view, or a big <pre> log, is a single StaticText holding the whole page.
	axMaxNodeText = 2000
	// axNodeByteBudget bounds the encoded nodes one read returns, so a tree of
	// long names cannot put megabytes of page text into the conversation.
	axNodeByteBudget = 256 * 1024

	// AccessibilityNodeTextLimit is axMaxNodeText for the tool result.
	AccessibilityNodeTextLimit = axMaxNodeText

	axTruncatedNodeLimit  = "node_limit"
	axTruncatedByteBudget = "byte_budget"
)

// AccessibilityNode is Chromium's computed semantics, not a DOM approximation.
// IDs and child IDs are snapshot-local; they are not reusable selectors.
type AccessibilityNode struct {
	ID             string         `json:"id"`
	ParentID       string         `json:"parent_id,omitempty"`
	ChildIDs       []string       `json:"child_ids,omitempty"`
	Role           string         `json:"role,omitempty"`
	Name           string         `json:"name,omitempty"`
	Description    string         `json:"description,omitempty"`
	TextClipped    bool           `json:"text_clipped,omitempty"`
	Ignored        bool           `json:"ignored"`
	IgnoredReasons []string       `json:"ignored_reasons,omitempty"`
	States         map[string]any `json:"states,omitempty"`
}

type AccessibilityRead struct {
	Context          seam.BrowserReadContext `json:"execution_context"`
	URL              string                  `json:"url"`
	Title            string                  `json:"title"`
	Nodes            []AccessibilityNode     `json:"nodes"`
	ObservedAt       string                  `json:"observed_at"`
	Truncated        bool                    `json:"truncated"`
	NodeLimit        int                     `json:"node_limit"`
	NodeCount        int                     `json:"source_node_count"`
	TruncatedBy      string                  `json:"truncated_by,omitempty"`
	ClippedTextNodes int                     `json:"clipped_text_nodes"`
	NodeBytes        int                     `json:"node_bytes"`
	NodeByteBudget   int                     `json:"node_byte_budget"`
	TabID            string                  `json:"tab_id"`
	TargetID         string                  `json:"target_id"`
	Generation       uint64                  `json:"generation"`
	Revision         uint64                  `json:"revision"`
	StartRevision    uint64                  `json:"start_revision"`
	DocumentRevision uint64                  `json:"document_revision"`
}

type axValue struct {
	Value any `json:"value"`
}

type axProperty struct {
	Name  string  `json:"name"`
	Value axValue `json:"value"`
}

type axNode struct {
	ID             string       `json:"nodeId"`
	ParentID       string       `json:"parentId"`
	ChildIDs       []string     `json:"childIds"`
	Role           axValue      `json:"role"`
	Name           axValue      `json:"name"`
	Description    axValue      `json:"description"`
	Ignored        bool         `json:"ignored"`
	IgnoredReasons []axProperty `json:"ignoredReasons"`
	Properties     []axProperty `json:"properties"`
}

var axStateNames = map[string]bool{
	"busy": true, "checked": true, "disabled": true, "expanded": true,
	"focused": true, "haspopup": true, "hidden": true, "invalid": true,
	"modal": true, "multiline": true, "multiselectable": true,
	"pressed": true, "readonly": true, "required": true, "selected": true,
}

func ParseAccessibilityRead(raw []byte, context seam.BrowserReadContext, url, title string) (AccessibilityRead, error) {
	if !context.Valid() {
		return AccessibilityRead{}, &NativeReadError{Code: "result_type", cause: axShapeError{"invalid native execution context"}}
	}
	if len(raw) == 0 {
		return AccessibilityRead{}, &NativeReadError{Code: "result_type", cause: axShapeError{"empty accessibility tree result"}}
	}
	sources, total, found, decodeErr := decodeAXNodes(raw, axMaxNodes)
	if decodeErr != nil || !found {
		if decodeErr == nil {
			decodeErr = errors.New("accessibility tree result has no nodes array")
		}
		return AccessibilityRead{}, &NativeReadError{Code: "result_type", cause: axShapeError{describeAXDecodeError(decodeErr, len(raw))}}
	}
	url, _ = clip(url, nativeMaxURL)
	title, _ = clip(title, nativeMaxTitle)
	result := AccessibilityRead{Context: context, URL: url, Title: title,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), NodeLimit: axMaxNodes,
		NodeCount: total, Nodes: make([]AccessibilityNode, 0, len(sources)), NodeByteBudget: axNodeByteBudget}
	for _, source := range sources {
		if source.ID == "" {
			return AccessibilityRead{}, &NativeReadError{Code: "result_type", cause: axShapeError{"accessibility node lacks identity"}}
		}
		node := accessibilityNode(source)
		size := encodedNodeBytes(node)
		if result.NodeBytes+size > axNodeByteBudget {
			result.Truncated, result.TruncatedBy = true, axTruncatedByteBudget
			break
		}
		result.NodeBytes += size
		if node.TextClipped {
			result.ClippedTextNodes++
		}
		result.Nodes = append(result.Nodes, node)
	}
	if result.TruncatedBy == "" && total > axMaxNodes {
		result.Truncated, result.TruncatedBy = true, axTruncatedNodeLimit
	}
	return result, nil
}

// accessibilityNode keeps Chromium's computed role, name and states, with the
// name and description clipped to axMaxNodeText.
func accessibilityNode(source axNode) AccessibilityNode {
	name, nameClipped := clip(axValueString(source.Name.Value), axMaxNodeText)
	description, descriptionClipped := clip(axValueString(source.Description.Value), axMaxNodeText)
	node := AccessibilityNode{ID: source.ID, ParentID: source.ParentID,
		ChildIDs: source.ChildIDs, Role: axValueString(source.Role.Value),
		Name: name, Description: description, TextClipped: nameClipped || descriptionClipped,
		Ignored: source.Ignored}
	for _, reason := range source.IgnoredReasons {
		if reason.Name != "" {
			node.IgnoredReasons = append(node.IgnoredReasons, reason.Name)
		}
	}
	for _, property := range source.Properties {
		name := strings.ToLower(property.Name)
		if axStateNames[name] && axPrimitive(property.Value.Value) {
			if node.States == nil {
				node.States = make(map[string]any)
			}
			node.States[name] = property.Value.Value
		}
	}
	return node
}

// encodedNodeBytes is the node's share of the tool result: its JSON plus the
// separating comma.
func encodedNodeBytes(node AccessibilityNode) int {
	encoded, err := json.Marshal(node)
	if err != nil {
		return axNodeByteBudget + 1
	}
	return len(encoded) + 1
}

func axValueString(value any) string {
	text, _ := value.(string)
	return text
}

func axPrimitive(value any) bool {
	switch value.(type) {
	case string, bool, float64:
		return true
	default:
		return false
	}
}
