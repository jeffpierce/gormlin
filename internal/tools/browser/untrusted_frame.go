package browser

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

// UntrustedWebContentNotice is host-authored provenance. It is attached after
// browser extraction; page-controlled data cannot alter it.
const UntrustedWebContentNotice = untrustedcontent.Notice

// WebContentSecurity is the stable metadata used by the JSON fallback frame.
// Its shape is ported from the quarry's internal/browser/trust.go.
type WebContentSecurity struct {
	Classification string `json:"classification"`
	Source         string `json:"source"`
	Instruction    string `json:"instruction"`
}

// NewWebContentSecurity creates host-authored security metadata for one
// browser action.
func NewWebContentSecurity(source string) WebContentSecurity {
	return WebContentSecurity{
		Classification: "untrusted_web_content",
		Source:         source,
		Instruction:    UntrustedWebContentNotice,
	}
}

// untrustedWebActions is data rather than a switch so the admission list has
// one visible, auditable definition. Ported from
// C:/Users/jeffr/projects/gormlin-app/internal/agent/tools/browser/untrusted_web_frame.go:16-23.
var untrustedWebActions = [...]string{
	"read_page",
	"read_accessibility_tree",
	"audit_accessibility",
	"measure_contrast",
	"type_into_selector",
	"scroll",
	"screenshot",
	"evaluate",
	"list_tabs",
	"select_option",
}

func actionReturnsUntrustedWebContent(action string) bool {
	return slices.Contains(untrustedWebActions[:], action)
}

type untrustedWebEnvelope struct {
	Security   WebContentSecurity `json:"security"`
	WebContent any                `json:"web_content"`
}

// frameUntrustedWebResult ports the quarry's security frame while emitting
// the clean-room tools.Block seam from internal/tools/result.go:48-88. Text
// remains text, JSON Data remains machine-readable, and image blocks carry
// the host-authored note in their Text field.
func frameUntrustedWebResult(ctx context.Context, action string, result any) (any, error) {
	security := NewWebContentSecurity("browser." + action)
	switch value := result.(type) {
	case tools.ToolResult:
		return frameToolResult(ctx, security, value)
	case *tools.ToolResult:
		if value == nil {
			return framedEnvelope(ctx, security, nil)
		}
		return frameToolResult(ctx, security, *value)
	case tools.Block:
		return frameToolResult(ctx, security, tools.ToolResult{Blocks: []tools.Block{value}})
	case []tools.Block:
		return frameToolResult(ctx, security, tools.ToolResult{Blocks: value})
	default:
		return framedEnvelope(ctx, security, value)
	}
}

func framedEnvelope(ctx context.Context, security WebContentSecurity, value any) (any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	frame, err := untrustedcontent.Text(security.Source, string(encoded))
	if err != nil {
		return nil, err
	}
	operationID := string(tools.ExecutionContextFrom(ctx).OperationID)
	untrustedcontent.Receipt(ctx, "tools.browser", operationID, security.Source, "frame", "browser output is untrusted", frame)
	return tools.MarshalResult(untrustedWebEnvelope{Security: security, WebContent: frame.Text})
}

func frameToolResult(ctx context.Context, security WebContentSecurity, value tools.ToolResult) (tools.ToolResult, error) {
	rawContent := value.Content
	if rawContent == "" {
		rawContent = blockText(value.Blocks)
	}

	blocks := append([]tools.Block(nil), value.Blocks...)
	if len(blocks) == 0 {
		blocks = []tools.Block{{Type: tools.BlockTypeText, Text: rawContent}}
	}
	frames := make([]untrustedcontent.Frame, 0, len(blocks)+1)
	for i := range blocks {
		if blocks[i].Type == tools.BlockTypeJSON {
			encoded := blocks[i].Data
			if len(encoded) == 0 {
				encoded = []byte(blocks[i].Text)
			}
			if json.Valid(encoded) {
				sanitized, counts, err := untrustedcontent.SanitizeJSONValues(encoded)
				if err != nil {
					return tools.ToolResult{}, err
				}
				frame, err := untrustedcontent.Markers(security.Source, counts)
				if err != nil {
					return tools.ToolResult{}, err
				}
				frame.Text = frame.Wrap(string(sanitized))
				blocks[i].Data = sanitized
				blocks[i].Text = frame.Text
				frames = append(frames, frame)
				continue
			}
			// Not JSON after all: frame it as text instead of failing the whole
			// browser result. The seam keeps Data only when it is valid JSON.
			if blocks[i].Text == "" {
				blocks[i].Text = string(encoded)
			}
			blocks[i].Type, blocks[i].Data = tools.BlockTypeText, nil
		}
		// The frame belongs in Block.Text for every modality. In particular, an
		// image has no textual payload of its own, so this is its model-visible
		// provenance note while Data remains the raw image bytes.
		frame, err := untrustedcontent.Text(security.Source, blocks[i].Text)
		if err != nil {
			return tools.ToolResult{}, err
		}
		blocks[i].Text = frame.Text
		frames = append(frames, frame)
	}
	if len(blocks) == 1 && blocks[0].Type == tools.BlockTypeJSON {
		value.Content = blocks[0].Text
	} else {
		contentFrame, err := untrustedcontent.Text(security.Source, rawContent)
		if err != nil {
			return tools.ToolResult{}, err
		}
		frames = append(frames, contentFrame)
		value.Content = contentFrame.Text
	}
	value.Blocks = blocks
	execution := tools.ExecutionContextFrom(ctx)
	untrustedcontent.Receipt(ctx, "tools.browser", string(execution.OperationID), security.Source, "frame", "browser output is untrusted", frames...)
	return value, nil
}

func blockText(blocks []tools.Block) string {
	var out strings.Builder
	for _, block := range blocks {
		if block.Text == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString(block.Text)
	}
	return out.String()
}
