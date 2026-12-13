package childreport

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const MaxReportImages = 8

// FinalTextForResult returns only the canonical report designated by the
// enclosing provider result. Native results without a report reference never
// fall back to commentary or flat-response ordering.
func FinalTextForResult(result *seam.Result) (string, bool) {
	content, found := FinalAssistantContentForResult(result)
	if content == nil {
		return "", found
	}
	return textBlocks(*content), found
}

// AssistantReportContent resolves a report reference against existing
// canonical content. The returned content is presentation-only; the source
// transcript remains untouched.
func AssistantReportContent(result *seam.Result) (*seam.Content, error) {
	if result == nil || result.FinalAssistantReport == nil {
		return nil, fmt.Errorf("assistant report reference is absent")
	}
	ref := result.FinalAssistantReport
	switch ref.Kind {
	case seam.AssistantReportUnavailable:
		if ref.WorkingTurnSequence != nil || len(ref.ProviderItemIDs) != 0 {
			return nil, fmt.Errorf("unavailable report has coordinates")
		}
		return nil, nil
	case seam.AssistantReportWorkingTurn:
		if ref.WorkingTurnSequence == nil || len(ref.ProviderItemIDs) != 0 || result.WorkingTurns == nil {
			return nil, fmt.Errorf("working-turn report coordinates are incomplete")
		}
		for _, turn := range result.WorkingTurns.Turns {
			if turn.Sequence == *ref.WorkingTurnSequence {
				if turn.Role != seam.WorkingTurnAssistant {
					return nil, fmt.Errorf("referenced working turn is not assistant-authored")
				}
				content := presentationBlocks(turn.Content, result.OperationID)
				if len(content.Blocks) == 0 {
					return nil, fmt.Errorf("referenced working turn has no report content")
				}
				return &content, nil
			}
		}
		return nil, fmt.Errorf("referenced working turn was not retained")
	case seam.AssistantReportProviderItems:
		if len(ref.ProviderItemIDs) == 0 || ref.WorkingTurnSequence != nil || result.Response == nil {
			return nil, fmt.Errorf("provider-item report coordinates are incomplete")
		}
		content := seam.Content{}
		seen := make(map[string]bool, len(ref.ProviderItemIDs))
		for _, id := range ref.ProviderItemIDs {
			if id == "" || seen[id] {
				return nil, fmt.Errorf("provider-item report identity is empty or duplicated")
			}
			seen[id] = true
			found := false
			for _, block := range result.Response.Blocks {
				if block.ProviderItemID != id || block.ProviderPhase != "final_answer" {
					continue
				}
				found = true
				if block.Type == seam.ContentBlockText {
					content.Blocks = append(content.Blocks, block)
				} else if block.Type == seam.ContentBlockImage && imageReferenceCount(content.Blocks) < MaxReportImages {
					if image, ok := imageReference(block, result.OperationID); ok {
						content.Blocks = append(content.Blocks, image)
					}
				}
			}
			if !found {
				return nil, fmt.Errorf("referenced final provider item was not retained")
			}
		}
		if len(content.Blocks) == 0 {
			return nil, fmt.Errorf("referenced provider items have no report content")
		}
		return &content, nil
	default:
		return nil, fmt.Errorf("assistant report reference kind is unsupported")
	}
}

func presentationBlocks(content seam.Content, operationID seam.OpaqueID) seam.Content {
	out := seam.Content{}
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			out.Blocks = append(out.Blocks, block)
		} else if block.Type == seam.ContentBlockImage && imageReferenceCount(out.Blocks) < MaxReportImages {
			if image, ok := imageReference(block, operationID); ok {
				out.Blocks = append(out.Blocks, image)
			}
		}
	}
	return out
}

// ImageReferences returns only immutable object references from a selected
// assistant report. Image bytes and provider continuation state never cross
// the child-result boundary.
func ImageReferences(content seam.Content) []seam.ContentBlock {
	images := make([]seam.ContentBlock, 0, MaxReportImages)
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockImage && len(images) < MaxReportImages {
			if image, ok := imageReference(block, ""); ok {
				images = append(images, image)
			}
		}
	}
	return images
}

func imageReferenceCount(blocks []seam.ContentBlock) int {
	count := 0
	for _, block := range blocks {
		if block.Type == seam.ContentBlockImage {
			count++
		}
	}
	return count
}

func imageReference(block seam.ContentBlock, operationID seam.OpaqueID) (seam.ContentBlock, bool) {
	if !objectReference(block.URI) || block.Size <= 0 || block.MediaType == "" {
		return seam.ContentBlock{}, false
	}
	var generated *seam.GeneratedMedia
	if block.Generated != nil {
		copy := *block.Generated
		copy.Tool = boundedString(copy.Tool, 64)
		if operationID != "" {
			copy.SourceOperationID = operationID
		}
		copy.Model = boundedString(copy.Model, 128)
		copy.Generator = boundedString(copy.Generator, 128)
		copy.RevisedPrompt = boundedString(copy.RevisedPrompt, seam.MaxGeneratedPromptBytes)
		copy.Size = boundedString(copy.Size, 32)
		copy.Quality = boundedString(copy.Quality, 32)
		copy.Background = boundedString(copy.Background, 32)
		if copy.Failure != nil {
			failure := *copy.Failure
			failure.Code = boundedString(failure.Code, 64)
			failure.Message = boundedString(failure.Message, 400)
			copy.Failure = &failure
		}
		generated = &copy
	}
	return seam.ContentBlock{Type: seam.ContentBlockImage, URI: block.URI,
		MediaType: boundedString(block.MediaType, 128), Size: block.Size,
		Filename: boundedString(block.Filename, 256), Generated: generated}, true
}

func objectReference(uri string) bool {
	const prefix = "gormlin-objects://sha256/"
	if !strings.HasPrefix(uri, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(uri, prefix), "/")
	if len(parts) != 3 || len(parts[2]) != 64 || parts[0] != parts[2][:2] || parts[1] != parts[2][2:4] {
		return false
	}
	for _, r := range parts[2] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return utf8.ValidString(uri)
}

func textBlocks(content seam.Content) string {
	var out strings.Builder
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			out.WriteString(block.Text)
		}
	}
	return out.String()
}
