package message

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const imageNotAcceptedNoticeCode = "NOTICE-IMAGE-NOT-ACCEPTED"

// notAccepted handles a user or assistant image the selected model cannot
// take. The newest admitted message's own image is refused by name: the user
// just attached it, nothing has been sent, and they can remove it. Every other
// image is replaced, in this request's provider view only, by a placeholder
// naming the model, so a conversation that once carried an image stays usable
// on a text-only model. That includes an inbox message delivered into a
// running tool round: it was never admitted, earlier rounds already reached
// the provider, and failing the turn there would strand both. The object is
// never read: an omitted image cannot block the request. Subagent-generated
// images always become named notes instead of refusing the parent turn.
func (h *imageHydrator) notAccepted(b *seam.ContentBlock, assistant bool) error {
	pinned := h.pinned(!assistant)
	if isSubagentGeneratedImage(b) {
		if !h.planning {
			h.childImageNote(b, "route_does_not_deliver_tool_images")
		}
		return nil
	}
	if pinned && h.newest.admitted {
		return &imageRefusal{reason: reasonImageInputNotAccepted, model: h.model, basis: h.basis, err: fmt.Errorf(
			"the newest message attaches an image and %s does not take image input on this route (basis=%s)",
			placeholderModel(h.model), h.basis)}
	}
	h.tally.notAccepted++
	h.tally.notAcceptedB += max(b.Size, 0)
	if pinned {
		h.tally.notAcceptedNew++
	}
	if !h.planning {
		*b = seam.ContentBlock{Type: seam.ContentBlockText, Text: notAcceptedPlaceholder(*b, h.model, h.basis)}
	}
	return nil
}

// notAcceptedPlaceholder sits on its own line, like omittedPlaceholder, and
// names the model and the file so the model can still refer to the image.
func notAcceptedPlaceholder(b seam.ContentBlock, model, basis string) string {
	text := "[image omitted: " + placeholderModel(model) + " does not accept images"
	switch basis {
	case outcome.ImageBasisRoute:
		text = "[image omitted: images are not sent to " + placeholderModel(model) + " on this route"
	case outcome.ImageBasisProvider:
		text = "[image omitted: the provider rejected images for " + placeholderModel(model)
	}
	if name := placeholderFilename(b.Filename); name != "" {
		text += "; filename " + name
	}
	return "\n" + text + "]\n"
}

func placeholderModel(model string) string {
	if name := placeholderFilename(model); name != "" {
		return name
	}
	return "the selected model"
}

// inputModalities names the retained modality fact for logs: the reported
// list, or "not_reported" when the inventory reported none.
func inputModalities(route *seam.RouteModelCoordinate) string {
	if route == nil || route.Capabilities == nil || len(route.Capabilities.InputModalities) == 0 {
		return "not_reported"
	}
	return strings.Join(route.Capabilities.InputModalities, ",")
}

// modelReportsNoImageInput reports a retained modality list without "image".
// An absent list is unknown, never "no".
func modelReportsNoImageInput(route *seam.RouteModelCoordinate) bool {
	if route == nil || route.Capabilities == nil || len(route.Capabilities.InputModalities) == 0 {
		return false
	}
	for _, modality := range route.Capabilities.InputModalities {
		if modality == "image" {
			return false
		}
	}
	return true
}

// imageBasis names why images would not be sent to the selected model. The
// model's own text-only fact wins; otherwise a route adapter whose
// model-agnostic SupportsImageInput is absent or false sends no images for
// any model, which says nothing about the model itself; otherwise the
// adapter's per-model fact declined images.
func imageBasis(adapter seam.ProviderAdapter, req seam.DispatchRequest) string {
	if modelReportsNoImageInput(req.RouteModel) {
		return outcome.ImageBasisModel
	}
	if c, ok := adapter.(interface{ SupportsImageInput() bool }); !ok || !c.SupportsImageInput() {
		return outcome.ImageBasisRoute
	}
	return outcome.ImageBasisModel
}

// observeImagesNotAccepted reports images replaced because the model does not
// take images: a Warn receipt with the exact counts and a visible notice once
// per conversation and model. Failure to record the notice never blocks the
// request.
func (a *Authority) observeImagesNotAccepted(ctx context.Context, req seam.DispatchRequest, t imageTally, basis string) {
	if t.notAccepted == 0 {
		return
	}
	log := a.imageLog(req)
	notice, noticeReason, noticeErr := a.noticeImageOnce(ctx, req, log, imageNotAcceptedNoticeCode,
		outcome.ImagesNotSentNotice(placeholderModel(req.Binding.VendorModelID), basis))
	fields := []any{"receipt", true, "decision_point", "context_assembly", "reason", "image_input_not_accepted",
		"images_replaced", t.notAccepted, "replaced_bytes", t.notAcceptedB,
		"newest_message_images_replaced", t.notAcceptedNew,
		"input_modalities", inputModalities(req.RouteModel), "basis", basis,
		"durable_transcript", "unchanged", "notice", notice}
	if noticeReason != "" {
		fields = append(fields, "notice_reason", noticeReason)
	}
	if noticeErr != nil {
		fields = append(fields, "notice_cause", noticeErr)
	}
	log.Info("message: images replaced by placeholders", append(fields, "effect", "the model sees placeholders instead of the images")...)
}
