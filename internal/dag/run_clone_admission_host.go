package dag

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Pending child commands retain host-only attachment and content metadata
// while a live run is copied. The retained JSON alone cannot restore them.
func copyPendingAdmissionHostFields(source, target *runDoc) error {
	if source == nil {
		return nil
	}
	var attachments map[*seam.AttachmentCoordinate]*seam.AttachmentCoordinate
	for i, task := range source.Tasks {
		if task == nil {
			continue
		}
		if i >= len(target.Tasks) || target.Tasks[i] == nil {
			return fmt.Errorf("pending admission host clone lost its task")
		}
		for j, attempt := range task.Attempts {
			if attempt == nil || attempt.AdmissionPending == nil {
				continue
			}
			if j >= len(target.Tasks[i].Attempts) || target.Tasks[i].Attempts[j] == nil || target.Tasks[i].Attempts[j].AdmissionPending == nil {
				return fmt.Errorf("pending admission host clone lost its command")
			}
			original, copy := attempt.AdmissionPending, target.Tasks[i].Attempts[j].AdmissionPending
			if original.OriginalAttachment != nil {
				attachment := attachments[original.OriginalAttachment]
				if attachment == nil {
					value := *original.OriginalAttachment
					attachment = &value
					if attachments == nil {
						attachments = make(map[*seam.AttachmentCoordinate]*seam.AttachmentCoordinate)
					}
					attachments[original.OriginalAttachment] = attachment
				}
				copy.OriginalAttachment = attachment
			}
			if err := copyPendingContentHostFields(original.Input, &copy.Input); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyPendingContentHostFields(source seam.Content, target *seam.Content) error {
	if len(source.Blocks) != len(target.Blocks) {
		return fmt.Errorf("pending admission host clone lost its content blocks")
	}
	for i, block := range source.Blocks {
		out := &target.Blocks[i]
		out.HostPromptMetadata = block.HostPromptMetadata
		out.HostGoalControlMetadata = block.HostGoalControlMetadata
		if block.ToolResult == nil {
			continue
		}
		if out.ToolResult == nil {
			return fmt.Errorf("pending admission host clone lost its tool result")
		}
		out.ToolResult.EndTurn = block.ToolResult.EndTurn
		if err := copyPendingContentHostFields(block.ToolResult.Content, &out.ToolResult.Content); err != nil {
			return err
		}
	}
	return nil
}
