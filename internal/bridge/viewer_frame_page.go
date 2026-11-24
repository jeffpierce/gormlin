package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Four scanned frames keep the batch within the LAN message bound even at the journal payload limit.
const viewerFramePageLimit = 4

// ReadViewerFramePage reads a projected journal page for a host-owned viewer
// coordinate. The publisher owns the viewer lifetime and the decision to post
// the returned snapshot.
func ReadViewerFramePage(ctx context.Context, deps Deps, coord seam.AttachmentCoordinate, after int64) (seam.ConversationFramePage, error) {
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
	page, err := deps.Journal.ReadFrames(ctx, coord, after, viewerFramePageLimit)
	if err != nil {
		return empty, err
	}
	page.Frames, err = pageFrames(page.Frames)
	if err != nil {
		return empty, err
	}
	if err := validate(); err != nil {
		return empty, err
	}
	return page, nil
}

func viewerFramePageError(code seam.Code, cause, message string) error {
	return seam.TypedError{
		Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationInternalDiagnostic,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/bridge", Type: cause},
	}
}
