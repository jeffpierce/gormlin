package openai

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Chat Completions takes image parts only in user content: a role=tool
// message is text. Ruling gormlin:189 (gormlin_bugs:261): the images a run of
// tool results carried go in ONE role=user message right after those tool
// messages, as image_url data URLs, each after a text part naming the tool
// call it came from. The tool message says where its image went. An image
// this encoder cannot send (media type, size) keeps the text reference and is
// counted as withheld with its cause. The Responses endpoint carries the
// image inside function_call_output instead (toolResultParts).

// chatToolImage is one tool-result image bound for the user message.
type chatToolImage struct {
	callID, tool string
	url          string
	bytes        int64
}

// chatToolImageReport is what one request did with tool-result images.
type chatToolImageReport struct {
	sent     []chatToolImage
	withheld map[string][]chatToolImage // cause (too_large, unsupported_mime) -> images
	// userImages/userBytes: images in user turns (attachments), sent as
	// image_url parts of those turns.
	userImages int
	userBytes  int64
}

func (r *chatToolImageReport) withhold(cause string, image chatToolImage) {
	if r.withheld == nil {
		r.withheld = map[string][]chatToolImage{}
	}
	r.withheld[cause] = append(r.withheld[cause], image)
}

// toolResultMessage fills a tool message for the endpoint in use.
func (b *requestBuilder) toolResultMessage(message *wireMessage, result seam.ToolResult) error {
	if b.responses {
		parts, err := toolResultParts(result)
		message.Parts = parts
		return err
	}
	content, images, err := b.chatToolResult(result)
	message.Content, message.toolImages = content, images
	return err
}

// chatToolResult renders a tool result as tool-message text and the hydrated
// images that go in the user message after it. An image the authority did not
// hydrate (the route does not deliver tool images, or the request image
// budget left it out) is already its text reference.
func (b *requestBuilder) chatToolResult(result seam.ToolResult) (string, []chatToolImage, error) {
	text := make([]string, 0, len(result.Content.Blocks)+1)
	var images []chatToolImage
	for _, block := range result.Content.Blocks {
		if block.Type == seam.ContentBlockImage && len(block.Data) > 0 && string(block.Data) != "null" {
			image := chatToolImage{callID: string(result.ToolCallID), tool: b.calls[result.ToolCallID].Name, bytes: max(block.Size, 0)}
			url, err := imageDataURL(block)
			cause := chatImageWithheldCause(err)
			if err != nil && cause == "" {
				return "", nil, err // undecodable hydrated data: a host defect, refused as on Responses
			}
			if cause != "" {
				b.replay.toolImages.withhold(cause, image)
			} else {
				image.url = url
				images = append(images, image)
				b.replay.toolImages.sent = append(b.replay.toolImages.sent, image)
				text = append(text, sentImageMarker(block))
				continue
			}
		}
		if rendered := provider.ToolBlockText(block, result.OriginalResult); rendered != "" {
			text = append(text, rendered)
		}
	}
	if supplement := provider.ToolResultSupplement(result.StructuredContent, result.Metadata, result.OriginalResult); supplement != "" {
		text = append(text, supplement)
	}
	return strings.Join(text, "\n"), images, nil
}

// chatImageWithheldCause maps an image the endpoint cannot take to its log
// cause; "" for no error or for an error that is not a withholding.
func chatImageWithheldCause(err error) string {
	var refusal *provider.RequestRefusal
	if err == nil || !errors.As(err, &refusal) {
		return ""
	}
	switch refusal.Reason {
	case "image_too_large":
		return "too_large"
	case "image_type_unsupported":
		return "unsupported_mime"
	}
	return ""
}

func sentImageMarker(block seam.ContentBlock) string {
	marker := fmt.Sprintf("[%s image, %d bytes: attached in the user message after the tool results, labelled with this tool call's id]", block.MediaType, max(block.Size, 0))
	if block.Text != "" {
		marker += "\n" + block.Text
	}
	return marker
}

// chatWireMessages is the Chat Completions message list: tool images moved
// into their user message, and user attachments counted for the log. An
// earlier generated image is counted on its own replay line instead.
func (b *requestBuilder) chatWireMessages() []any {
	for _, m := range b.messages {
		if m.Role != "user" {
			continue
		}
		for _, p := range m.Parts {
			if p.Type == "image" && !p.generated {
				b.replay.toolImages.userImages++
				b.replay.toolImages.userBytes += dataURLBytes(p.ImageURL)
			}
		}
	}
	return chatMessages(withToolImageMessages(b.messages))
}

// dataURLBytes is the decoded size of a base64 data URL's payload.
func dataURLBytes(url string) int64 {
	_, payload, _ := strings.Cut(url, ";base64,")
	return int64(len(payload)*3/4 - strings.Count(payload[max(len(payload)-2, 0):], "="))
}

// withToolImageMessages inserts, after each run of tool messages whose
// results carried images, one user message holding those images.
func withToolImageMessages(messages []wireMessage) []wireMessage {
	out := make([]wireMessage, 0, len(messages)+1)
	var pending []chatToolImage
	emit := func() {
		if len(pending) > 0 {
			out = append(out, toolImageMessage(pending))
			pending = nil
		}
	}
	for _, m := range messages {
		if m.Role != "tool" {
			emit()
		}
		out = append(out, m)
		pending = append(pending, m.toolImages...)
	}
	emit()
	return out
}

func toolImageMessage(images []chatToolImage) wireMessage {
	perCall := map[string]int{}
	for _, image := range images {
		perCall[image.callID]++
	}
	seen := map[string]int{}
	message := wireMessage{Role: "user"}
	for _, image := range images {
		seen[image.callID]++
		label := fmt.Sprintf("Image %d of %d returned by tool call %s (%s):", seen[image.callID], perCall[image.callID], image.callID, image.tool)
		message.Parts = append(message.Parts, wirePart{Type: "text", Text: label}, wirePart{Type: "image", ImageURL: image.url})
	}
	return message
}
