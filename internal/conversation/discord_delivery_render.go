package conversation

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func discordText(content *seam.Content) string {
	var out strings.Builder
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			out.WriteString(block.Text)
		} else if block.GeneratedWithoutObject() {
			// A named image-generation failure has no file to attach; Discord
			// gets its reason instead of a silently missing image.
			failure := block.Generated.Failure
			if failure == nil {
				failure = &seam.GeneratedMediaFailure{Code: "not_generated", Message: "The image was not generated."}
			}
			fmt.Fprintf(&out, "[Image generation failed: %s (%s)]", failure.Message, failure.Code)
		} else if block.Type == seam.ContentBlockResource && block.URI == "" {
			var outcome struct {
				Filename string `json:"filename"`
				Status   string `json:"status"`
			}
			if json.Unmarshal(block.Data, &outcome) == nil && outcome.Status == "unavailable" {
				name := outcome.Filename
				if name == "" {
					name = block.Filename
				}
				if name == "" {
					name = "file"
				}
				fmt.Fprintf(&out, "[Attachment unavailable: %s]", name)
			}
		}
	}
	return out.String()
}

func discordAttachments(content *seam.Content) []seam.DiscordRenderAttachment {
	attachments := make([]seam.DiscordRenderAttachment, 0)
	seen := make(map[string]bool)
	for _, block := range content.Blocks {
		media := block.Type == seam.ContentBlockImage || block.Type == seam.ContentBlockAudio ||
			block.Type == seam.ContentBlockDocument || block.Type == seam.ContentBlockResource
		if !media || block.GeneratedWithoutObject() {
			continue // a named image-generation failure has no file to attach
		}
		if block.Type == seam.ContentBlockResource && block.URI == "" {
			var outcome struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(block.Data, &outcome) == nil && outcome.Status == "unavailable" {
				continue
			}
		}
		if block.URI != "" && seen[block.URI] {
			continue
		}
		name := block.Filename
		if name == "" {
			name = "file"
		}
		if !strings.HasPrefix(block.URI, "gormlin-objects://sha256/") {
			attachments = append(attachments, seam.DiscordRenderAttachment{Filename: name})
			continue
		}
		seen[block.URI] = true
		attachments = append(attachments, seam.DiscordRenderAttachment{URI: block.URI, Filename: name, MediaType: block.MediaType, Size: block.Size})
	}
	return attachments
}
