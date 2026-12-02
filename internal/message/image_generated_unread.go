package message

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// generatedUnread lists, for one request, the earlier model-generated images
// the adapter would have sent as image input whose stored object could not be
// read (each goes as the adapter's text note instead, reason bytes_missing on
// its "history carried earlier generated images" line), and the ones that
// were read, which end a temporary outage.
type generatedUnread struct {
	images []unreadImage
	read   []string // immutable gormlin-objects URIs read this request
}

// unreadImage is one unread object. Gormlin-authored metadata only: the URI,
// the object store's code, and the cause text (digest, code, OS error), never
// content.
type unreadImage struct {
	uri     string
	code    string // objects.Code*, or the host refusal reason when the store was not reached
	cause   string
	osError string // the OS error text without its path, when there is one
}

// lost distinguishes missing or corrupt bytes from other permanent failures:
// only a missing or corrupt object should suggest restoring from backup.
func (u unreadImage) lost() bool {
	return u.code == objects.CodeMissing || u.code == objects.CodeCorrupt
}

// permanent is a broken reference, unavailable wiring, or invalid object: a read retry cannot fix it.
func (u unreadImage) permanent() bool {
	switch u.code {
	case reasonImageReferenceInvalid, objects.CodeInvalid, objects.CodeTooLarge:
		return true
	default:
		return u.lost()
	}
}

// hydrateGenerated reads one earlier generated image for the adapter. A
// history image never fails the turn (Jeff, 2026-12-01): when its object is
// missing or unreadable the block is left without bytes and the adapter sends
// the note. The request image budget is still a hard bound.
func (h *imageHydrator) hydrateGenerated(b *seam.ContentBlock) error {
	err := h.hydrate(b, false)
	if err == nil {
		h.generatedUnread.read = append(h.generatedUnread.read, b.URI)
		return nil
	}
	if errors.Is(err, errImageRequestBudget) || h.ctx.Err() != nil {
		return err
	}
	b.Data = nil
	h.generatedUnread.images = append(h.generatedUnread.images, classifyUnread(b.URI, err))
	return nil
}

func classifyUnread(uri string, err error) unreadImage {
	u := unreadImage{uri: uri, cause: err.Error()}
	var objectErr *objects.Error
	var refusal *imageRefusal
	switch {
	case errors.As(err, &objectErr):
		u.code = objectErr.Code
	case errors.As(err, &refusal):
		u.code = refusal.reason
	default:
		u.code = "unknown"
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		u.osError = pathErr.Err.Error()
	}
	return u
}

// Only active operation IDs need deduplication: finalized IDs cannot
// redispatch. Hold Authority.mu while the tracker checks membership so a
// completing turn cannot be dropped from the set during accounting.
func (a *Authority) recordGeneratedUnread(operation seam.OpaqueID, u generatedUnread) unreadEvents {
	if len(u.images) == 0 {
		if len(u.read) == 0 {
			return unreadEvents{}
		}
		return a.generatedUnreadRecord.record(operation, u)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inFlight[operation] == nil {
		// Some input preparation callers have no registered operation. Use the
		// bounded conservative policy rather than assuming any ID is retired.
		return a.generatedUnreadRecord.record(operation, u)
	}
	return a.generatedUnreadRecord.recordWithLive(operation, u, time.Time{}, func(id seam.OpaqueID) bool {
		return a.inFlight[id] != nil
	})
}

// logGeneratedUnread writes the per-request INFO, then what the process-wide
// record says is new (image_generated_unread_record.go): ERROR the first time
// an object is found permanently unreadable, WARN once per sustained temporary outage, INFO
// when that outage ends, and one INFO if the record saturates.
func (a *Authority) logGeneratedUnread(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, u generatedUnread) {
	// The image logger already names the operation, conversation, route type and model.
	keys := []any{"decision_point", "generated_image_hydration", "account_id", req.Binding.AccountID}
	if len(u.images) > 0 {
		first := u.images[0]
		log.InfoContext(ctx, "message: earlier generated image could not be read; its note is sent instead",
			append(keys, "unread_images", len(u.images), "first_code", first.code, "first_cause", first.cause,
				"effect", "the model gets the text note for that image; the turn continues")...)
	}
	events := a.recordGeneratedUnread(req.Command.OperationID, u)
	if failed := events.readerMissing; failed != nil {
		log.ErrorContext(ctx, "message: generated images have no object reader",
			append(keys, "code", failed.code, "cause", failed.cause,
				"effect", "all earlier generated images are sent as text notes; logged once per process")...)
	}
	for _, failed := range events.lost {
		fields := append(keys, "object_uri", failed.uri, "code", failed.code, "cause", failed.cause, "os_error", failed.osError,
			"effect", "turns that carry this image send the text note in its place")
		if failed.lost() {
			log.ErrorContext(ctx, "message: earlier generated image's stored object is lost",
				append(fields, "action", "restore the object from a backup of the object store, or ignore if it was deleted on purpose; logged once per object per process")...)
		} else {
			log.ErrorContext(ctx, "message: earlier generated image is permanently unreadable", fields...)
		}
	}
	for _, warning := range events.sustained {
		outage := warning.image
		log.WarnContext(ctx, "message: earlier generated image keeps failing to read",
			append(keys, "object_uri", outage.uri, "code", outage.code, "cause", outage.cause, "os_error", outage.osError,
				"operations", warning.operations,
				"effect", "turns that carry this image send the text note until the object store can read it again",
				"action", "check the object store's disk, permissions, or what holds the file open; logged once per outage, with an INFO when it reads again")...)
	}
	for _, uri := range events.countBounded {
		log.InfoContext(ctx, "message: generated image outage operation count bounded",
			append(keys, "object_uri", uri, "tracked_operations", unreadOperationLimit,
				"effect", "recovery will report a lower bound rather than double-count a redispatch")...)
	}
	for _, back := range events.recovered {
		countKey := "failed_operations"
		if back.countBounded {
			countKey = "failed_operations_at_least"
		}
		log.InfoContext(ctx, "message: earlier generated image reads again",
			append(keys, "object_uri", back.uri, countKey, back.operations,
				"effect", "the image goes to the model again; the outage warned about earlier is over")...)
	}
	if events.saturated {
		log.InfoContext(ctx, "message: generated image unread tracking saturated",
			append(keys, "tracked_objects", unreadRecordLimit,
				"effect", "objects not yet tracked have only their per-request INFO while the tracking limit remains full")...)
	}
}
