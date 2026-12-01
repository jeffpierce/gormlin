package message

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// generatedUnread counts earlier model-generated images the adapter would
// have sent as image input whose stored object could not be read for this
// request. Each goes as the adapter's text note instead (reason bytes_missing
// on its "history carried earlier generated images" line).
type generatedUnread struct {
	count      int
	firstCause string // the first failure's Gormlin-authored cause (digest, error); never content
}

// hydrateGenerated reads one earlier generated image for the adapter. A
// history image never fails the turn (Jeff, 2026-12-01): when its object is
// missing or unreadable the block is left without bytes and the adapter sends
// the note. The request image budget is still a hard bound.
func (h *imageHydrator) hydrateGenerated(b *seam.ContentBlock) error {
	err := h.hydrate(b, false)
	if err == nil || errors.Is(err, errImageRequestBudget) || h.ctx.Err() != nil {
		return err
	}
	b.Data = nil
	h.generatedUnread.count++
	if h.generatedUnread.firstCause == "" {
		h.generatedUnread.firstCause = err.Error()
	}
	return nil
}

func (u generatedUnread) log(ctx context.Context, log *slog.Logger, req seam.DispatchRequest) {
	if u.count == 0 {
		return
	}
	log.InfoContext(ctx, "message: earlier generated image could not be read; its note is sent instead",
		"decision_point", "generated_image_hydration", "account_id", req.Binding.AccountID,
		"unread_images", u.count, "first_cause", u.firstCause,
		"effect", "the model gets the text note for that image; the turn continues")
}
