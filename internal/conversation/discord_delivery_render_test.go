package conversation

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A reply delivered to Discord whose image generation failed carries the
// named reason as text (it has no file to attach), so the Discord reader
// never sees a silently missing image.
func TestDiscordDeliveryNamesAFailedImageGeneration(t *testing.T) {
	content := &seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "Here is your image: "},
		{Type: seam.ContentBlockImage, ProviderItemID: "ig_1", Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration,
			Failure: &seam.GeneratedMediaFailure{Code: "moderation_blocked", Message: "Your request was rejected by the safety system."}}},
	}}
	text := discordText(content)
	if !strings.Contains(text, "[Image generation failed: Your request was rejected by the safety system. (moderation_blocked)]") {
		t.Fatalf("failure not named in Discord text: %q", text)
	}
	if attachments := discordAttachments(content); len(attachments) != 0 {
		t.Fatalf("a failed generation has no file to attach: %+v", attachments)
	}
}
