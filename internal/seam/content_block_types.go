package seam

// ContentBlockType enumerates the block kinds F01 needs to cover the stream
// event types of wire-contract.v1.md:82.
type ContentBlockType string

const (
	ContentBlockText       ContentBlockType = "text"
	ContentBlockReasoning  ContentBlockType = "reasoning"
	ContentBlockToolUse    ContentBlockType = "tool_use"
	ContentBlockToolResult ContentBlockType = "tool_result"
	// ContentBlockImage tags a block whose MediaType/Data (or URI once past
	// the inline threshold) carries image bytes. No ContentBlockJSON tag is
	// added here: structured tool results already have a dedicated shape via
	// ToolResult/Data on the existing tool_use/tool_result blocks, so a
	// separate top-level "json" Type would duplicate that path rather than
	// cover a gap. A model-produced image is the same block with Generated
	// provenance (generated_media.go).
	ContentBlockImage ContentBlockType = "image"
	// External tool modalities retain their ordered identity and immutable
	// object references even when a selected provider cannot render that kind.
	ContentBlockAudio        ContentBlockType = "audio"
	ContentBlockDocument     ContentBlockType = "document"
	ContentBlockResource     ContentBlockType = "resource"
	ContentBlockResourceLink ContentBlockType = "resource_link"
	ContentBlockOpaque       ContentBlockType = "opaque"
	// ContentBlockToolReference names a deferred tool a tool_search result
	// loaded (Text is the exact tool name). Anthropic expands it natively;
	// other routes render it as text and advertise the definition next round.
	ContentBlockToolReference ContentBlockType = "tool_reference"
)

// TextContent builds single-block text content so every leaf composes the
// simple case identically.
func TextContent(s string) Content {
	return Content{Blocks: []ContentBlock{{Type: ContentBlockText, Text: s}}}
}
