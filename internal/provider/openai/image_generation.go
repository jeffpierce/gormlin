package openai

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ImageGenerationModel is the one image model Gormlin's hosted tool runs.
// Pinning it keeps every image priced from OpenAI's published per-image table
// and names the generator in provenance. Read 2026-10-21: the image generation
// guide's "Calculating costs" section publishes gpt-image-2 per-image prices
// (low/medium/high x 1024x1024, 1024x1536, 1536x1024) under "Older-model
// pricing examples", says cached input pricing "applies only to the image
// generation tool in the Responses API" for GPT Image 2 and 2.5, and now
// suggests gpt-image-2.5-sunburst or gpt-image-2.5-flare for the tool's model
// field, which it prices per token only. The guide states no default model.
// A rejection of this model would fail every turn on an opted-in account (the
// tool rides every request) until the opt-in is turned off.
const ImageGenerationModel = "gpt-image-2"

// HostsImageGeneration reports a model this route can offer the hosted
// image_generation tool to once its account opts in: the models Gormlin sends
// to the Responses API, the only endpoint that hosts the tool. Discovery reads
// it so the composer can say "off for this account" from the same rule.
func HostsImageGeneration(model string) bool { return usesResponsesAPI(model) }

// imageOffer is the per-dispatch decision to offer OpenAI's hosted
// image_generation tool. Reason is a bounded code for logs and the host's
// capability receipt.
type imageOffer struct {
	offered bool
	reason  string
}

// imageGenerationOffer decides from the accepted request alone: the account's
// opt-in captured at acceptance (Jeff's ruling "B": default off), the endpoint
// (only the Responses API hosts the tool), and the request's purpose.
func imageGenerationOffer(req seam.DispatchRequest) imageOffer {
	switch {
	case req.Purpose == "context_compaction":
		return imageOffer{reason: "context_preparation"}
	case !usesResponsesAPI(req.Binding.VendorModelID):
		return imageOffer{reason: "chat_completions_endpoint"}
	case req.RequestSettings == nil || !req.RequestSettings.ImageGeneration:
		return imageOffer{reason: "account_opt_in_off"}
	}
	return imageOffer{offered: true, reason: "account_opted_in"}
}

// OutputMediaFor tells the host what to say about image output on this
// dispatch (seam.OutputMediaReporter).
func (*Adapter) OutputMediaFor(req seam.DispatchRequest) seam.OutputMediaCapability {
	offer := imageGenerationOffer(req)
	switch {
	case offer.offered:
		return seam.OutputMediaCapability{Images: seam.OutputImagesAvailable, Reason: offer.reason, Generator: ImageGenerationModel}
	case offer.reason == "account_opt_in_off":
		return seam.OutputMediaCapability{Images: seam.OutputImagesOffForAccount, Reason: offer.reason}
	case offer.reason == "chat_completions_endpoint":
		return seam.OutputMediaCapability{Images: seam.OutputImagesModelUnsupported, Reason: offer.reason}
	}
	return seam.OutputMediaCapability{Images: seam.OutputImagesRouteUnsupported, Reason: offer.reason}
}

// hostedImageTool is the Responses tool entry. Quality, size and background
// stay "auto" (OpenAI's defaults) so the image model chooses; the output item
// reports what it used and pricing reads that. Partial images are not
// requested: each would bill 100 extra image output tokens.
func hostedImageTool(offer imageOffer) []map[string]any {
	if !offer.offered {
		return nil
	}
	return []map[string]any{{"type": "image_generation", "model": ImageGenerationModel}}
}

func (o *dispatchObs) trackImages(images *responsesImages) {
	if o != nil {
		o.images = images
	}
}

// imageUsage merges the tracked image counts into the dispatch's usage.
func (o *dispatchObs) imageUsage(usage *seam.Usage) *seam.Usage {
	if o == nil {
		return usage
	}
	return o.images.usageFacts(usage)
}

// imageCall records one image call's start or outcome: item id, the stored
// object or the failure code. Never the prompt or the bytes.
func (o *dispatchObs) imageCall(ctx context.Context, message, itemID string, block *seam.ContentBlock) {
	if o == nil {
		return
	}
	attrs := []any{"receipt", true, "decision_point", "image_generation_call", "item_id", itemID,
		"generator", ImageGenerationModel, "elapsed_ms", o.elapsedMS()}
	if block != nil && block.Generated != nil && block.Generated.Failure != nil {
		o.log.WarnContext(ctx, message, append(attrs, "outcome", "failed", "code", block.Generated.Failure.Code)...)
		return
	}
	if block != nil {
		attrs = append(attrs, "outcome", "stored", "object_uri", block.URI, "bytes", block.Size, "media_type", block.MediaType)
		if g := block.Generated; g != nil {
			attrs = append(attrs, "size", g.Size, "quality", g.Quality, "width", g.Width, "height", g.Height)
		}
	}
	o.log.InfoContext(ctx, message, attrs...)
}

// logImageOffer records the decision at the point the request is built.
func (o *dispatchObs) imageOffer(ctx context.Context, offer imageOffer) {
	if o == nil {
		return
	}
	if offer.offered {
		o.log.InfoContext(ctx, "openai hosted image_generation tool offered", "receipt", true,
			"decision_point", "image_generation_offer", "reason", offer.reason, "generator", ImageGenerationModel)
		return
	}
	o.log.DebugContext(ctx, "openai hosted image_generation tool not offered",
		"decision_point", "image_generation_offer", "reason", offer.reason)
}
