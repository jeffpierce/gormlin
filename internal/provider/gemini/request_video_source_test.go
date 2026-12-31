package gemini

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both a function response and a user attachment travel as role=user. The
// same bytes must appear only in the latter, even for a document tool block.
func TestVideoInlineDataOnlyForUserAttachments(t *testing.T) {
	for _, tc := range []struct{ input, wire string }{
		{"video/mp4", "video/mp4"}, {"video/quicktime", "video/mov"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			const marker = "same video marker bytes"
			clip := hydratedFileBlock(seam.ContentBlockDocument, tc.input, "clip", marker)
			resource := clip
			resource.Type = seam.ContentBlockResource
			call := seam.ToolCall{ID: "call_video", Name: "read_clip", Arguments: json.RawMessage(`{}`)}
			result := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{resource, clip}}}
			response := seam.Content{Blocks: []seam.ContentBlock{
				{Type: seam.ContentBlockToolUse, ToolCall: &call}, {Type: seam.ContentBlockToolResult, ToolResult: &result}}}
			req := fileInputRequest(clip)
			req.History.Entries = []seam.TranscriptEntry{{Input: seam.TextContent("read clip"), Response: &response}}
			raw, plan, err := buildRequest(req, nil)
			if err != nil {
				t.Fatal(err)
			}
			var body wireRequest
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Contents) != 4 || len(body.Contents[2].Parts) != 1 || body.Contents[2].Parts[0].FunctionResponse == nil {
				t.Fatalf("want tool response without media parts: %s", raw)
			}
			text, _ := body.Contents[2].Parts[0].FunctionResponse.Response["content"].(string)
			for _, kind := range []string{"resource", "document"} {
				if !strings.Contains(text, kind+" attachment was not attached as media to this model; media type "+tc.input) {
					t.Fatalf("missing %s fallback with original MIME: %q", kind, text)
				}
			}
			parts := body.Contents[3].Parts
			var blob wireBlob
			if len(parts) != 2 || json.Unmarshal(parts[1].InlineData, &blob) != nil || blob.MimeType != tc.wire || blob.Data != base64.StdEncoding.EncodeToString([]byte(marker)) {
				t.Fatalf("want user video bytes as %s: %s", tc.wire, raw)
			}
			if plan.media.userParts != 1 || plan.media.toolParts != 0 || len(plan.media.withheld) != 2 {
				t.Fatalf("media = %+v", plan.media)
			}
			for _, w := range plan.media.withheld {
				if w.where != "tool_result" || w.mediaType != tc.input || w.reason != "media_type_not_accepted_by_gemini" {
					t.Fatalf("unexpected tool withholding: %+v", w)
				}
			}
		})
	}
}
