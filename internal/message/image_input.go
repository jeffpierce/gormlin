package message

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateImageInput runs before BeginDispatch can persist accepted input.
// Resolving bytes is deferred to dispatch; this boundary only admits canonical
// references, so a page cannot accidentally persist transient upload payloads.
//
// The request image budget applies to one user message, never a merged inbox
// batch: only the newest message's images are always sent, and earlier queued
// messages' images are trimmed with the replay at dispatch. So a message whose
// own images exceed the budget is refused by name here, while a batch of
// messages that each fit is admitted.
func validateImageInput(cmd seam.SendCommand) error {
	if _, _, err := measureImageInput(cmd.Input); err != nil {
		return err
	}
	if len(cmd.InboxBatch) == 0 {
		return imageMessageWithinBudget(cmd.Input)
	}
	for _, item := range cmd.InboxBatch {
		if err := imageMessageWithinBudget(item.Content); err != nil {
			return err
		}
	}
	return nil
}

// admitImageInput validates image input, then refuses by name, before
// anything is accepted, a newest message carrying images the selected model
// does not accept. Earlier queued messages' images are not refused here:
// dispatch replaces them with placeholders like the rest of the replay. An
// unknown modality is admitted; the provider is then the authority.
func admitImageInput(cmd seam.SendCommand, adapter seam.ProviderAdapter, binding seam.BindingCoordinate, route *seam.RouteModelCoordinate) error {
	if err := validateImageInput(cmd); err != nil {
		return err
	}
	content := cmd.Input
	if n := len(cmd.InboxBatch); n > 0 {
		content = cmd.InboxBatch[n-1].Content
	}
	if err := admitAttachmentDocuments(content, adapter); err != nil {
		return err
	}
	images := topLevelImages(content.Blocks)
	if images == 0 || adapter == nil ||
		adapterSupportsImageInput(adapter, seam.DispatchRequest{Command: cmd, Binding: binding, RouteModel: route}) {
		return nil
	}
	basis := imageBasis(adapter, seam.DispatchRequest{RouteModel: route})
	return &imageRefusal{reason: reasonImageInputNotAccepted, model: binding.VendorModelID, basis: basis, err: fmt.Errorf(
		"the newest message attaches %d image(s) and %s does not take image input on this route (route_type=%s input_modalities=%s basis=%s)",
		images, placeholderModel(binding.VendorModelID), binding.RouteTypeID, inputModalities(route), basis)}
}

func imageMessageWithinBudget(content seam.Content) error {
	count, total, err := measureImageInput(content)
	if err != nil {
		return err
	}
	if count > requestImageLimit.objects || total > requestImageLimit.bytes {
		return &imageRefusal{reason: reasonImageAttachmentLimit, err: fmt.Errorf(
			"this message attaches %d images (%s); one request carries at most %d images and %s",
			count, mib(total), requestImageLimit.objects, mib(requestImageLimit.bytes))}
	}
	return nil
}

// measureImageInput admits only canonical object references and returns the
// image count and decoded bytes they name.
func measureImageInput(input seam.Content) (int, int64, error) {
	count := 0
	var total int64
	var visit func(seam.Content, int) error
	visit = func(content seam.Content, depth int) error {
		if depth > 16 {
			return &imageRefusal{reason: reasonInvalidToolResultNested, err: errors.New("image input nesting exceeds limit")}
		}
		for _, block := range content.Blocks {
			if block.Type == seam.ContentBlockImage {
				if len(block.Data) != 0 {
					return invalidImageReference(errors.New("image input must reference an imported object, without inline data"))
				}
				ref, err := imageObjectRef(block)
				if err != nil {
					return invalidImageReference(err)
				}
				if (objects.Store{}).URI(ref) != block.URI {
					return invalidImageReference(errors.New("image object digest is invalid"))
				}
				count++
				total += ref.Size
			}
			if block.ToolResult != nil {
				if err := visit(block.ToolResult.Content, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := visit(input, 0)
	return count, total, err
}
