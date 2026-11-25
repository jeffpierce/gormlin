package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page is cut by bytes, not by a fixed frame count: up to viewerFramePageFrames scanned
// frames, trimmed to about the caller's byte budget (always at least one frame, so a single
// large frame still goes out whole, well under the LAN message bound).
const viewerFramePageFrames = 100

// ReadViewerFramePage reads a projected journal page for a host-owned viewer
// coordinate. The publisher owns the viewer lifetime and the decision to post
// the returned snapshot.
func ReadViewerFramePage(ctx context.Context, deps Deps, coord seam.AttachmentCoordinate, after int64, maxBytes int) (seam.ConversationFramePage, error) {
	var empty seam.ConversationFramePage
	if deps.Endpoint == nil || *deps.Endpoint != coord.Endpoint {
		return empty, viewerFramePageError(seam.CodeAttachmentStale, "viewer_endpoint_mismatch", "The frame page requires this viewer's host endpoint.")
	}
	selection, ok := deps.Conversations.(seam.ConversationSelectionStore)
	if !ok || deps.Journal == nil {
		return empty, viewerFramePageError(seam.CodeRouteUnavailable, "viewer_frame_authority_unavailable", "The viewer frame page authority is unavailable.")
	}

	validate := func() error {
		// The selection read qualifies the full registered endpoint under the
		// live-state lock. Its saved conversation is irrelevant to this page.
		if _, err := selection.ReadConversationSelection(ctx, coord.Endpoint); err != nil {
			return err
		}
		attachment, err := deps.Conversations.ValidateAttachment(ctx, coord)
		if err != nil {
			return err
		}
		if attachment.Closed || attachment.AttachmentID != coord.AttachmentID ||
			attachment.EndpointID != coord.Endpoint.EndpointID || attachment.ConversationID != coord.ConversationID ||
			attachment.Revision != coord.AttachmentRevision {
			return viewerFramePageError(seam.CodeAttachmentStale, "viewer_attachment_mismatch", "The frame page requires this viewer's exact open conversation attachment.")
		}
		return ctx.Err()
	}

	if err := validate(); err != nil {
		return empty, err
	}
	page, err := deps.Journal.ReadFrames(ctx, coord, after, viewerFramePageFrames)
	if err != nil {
		return empty, err
	}
	trimFramePageBytes(&page, maxBytes)
	page.Frames, err = pageFrames(page.Frames)
	if err != nil {
		return empty, err
	}
	if err := validate(); err != nil {
		return empty, err
	}
	return page, nil
}

// trimFramePageBytes keeps the leading frames whose payloads fit maxBytes. The cut page
// reports has_more and a through sequence at its last frame, so the next page resumes
// exactly after it; scanned frames past the cut are read again then.
func trimFramePageBytes(page *seam.ConversationFramePage, maxBytes int) {
	size := 0
	for i, f := range page.Frames {
		size += len(f.Payload)
		if size > maxBytes && i > 0 {
			page.Frames = page.Frames[:i]
			page.ThroughSequence = page.Frames[i-1].ConversationSequence
			page.HasMore = true
			return
		}
	}
}

func viewerFramePageError(code seam.Code, cause, message string) error {
	return seam.TypedError{
		Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationInternalDiagnostic,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/bridge", Type: cause},
	}
}
