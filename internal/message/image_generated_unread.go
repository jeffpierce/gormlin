package message

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// generatedUnread counts earlier model-generated images the adapter would
// have sent as image input whose stored object could not be read for this
// request. Each goes as the adapter's text note instead (reason bytes_missing
// on its "history carried earlier generated images" line).
type generatedUnread struct {
	count      int
	firstCause string   // the first failure's Gormlin-authored cause (digest, error); never content
	uris       []string // the unread objects' immutable gormlin-objects URIs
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
	h.generatedUnread.uris = append(h.generatedUnread.uris, b.URI)
	if h.generatedUnread.firstCause == "" {
		h.generatedUnread.firstCause = err.Error()
	}
	return nil
}

// unreadRepeatWarnAt is how many separate operations of one conversation
// must find the same stored image unreadable before it is a WARN: from then
// on every turn of that chat sends the note, which an operator can fix
// (restore the object store) and should hear about once.
const unreadRepeatWarnAt = 3

// unreadRepeatLimit bounds the tracked (conversation, object) pairs; past it
// the record starts over, which can only delay a WARN, never repeat one early.
const unreadRepeatLimit = 4096

type unreadKey struct {
	conversation seam.OpaqueID
	uri          string
}

type unreadSeen struct {
	lastOperation seam.OpaqueID
	operations    int
}

// generatedUnreadRepeats remembers, for the life of the process, how many
// operations found each conversation's stored generated image unreadable.
type generatedUnreadRepeats struct {
	mu   sync.Mutex
	seen map[unreadKey]unreadSeen
}

// record counts this operation for each unread object (a tool-loop redispatch
// of the same operation counts once) and returns the objects that reached
// unreadRepeatWarnAt operations just now.
func (r *generatedUnreadRepeats) record(conversation, operation seam.OpaqueID, uris []string) (sustained []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil || len(r.seen) >= unreadRepeatLimit {
		r.seen = map[unreadKey]unreadSeen{}
	}
	for _, uri := range uris {
		key := unreadKey{conversation: conversation, uri: uri}
		seen := r.seen[key]
		if seen.lastOperation == operation && seen.operations > 0 {
			continue
		}
		seen.lastOperation, seen.operations = operation, seen.operations+1
		r.seen[key] = seen
		if seen.operations == unreadRepeatWarnAt {
			sustained = append(sustained, uri)
		}
	}
	return sustained
}

func (a *Authority) logGeneratedUnread(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, u generatedUnread) {
	if u.count == 0 {
		return
	}
	log.InfoContext(ctx, "message: earlier generated image could not be read; its note is sent instead",
		"decision_point", "generated_image_hydration", "account_id", req.Binding.AccountID,
		"conversation_id", req.Command.ConversationID, "unread_images", u.count, "first_cause", u.firstCause,
		"effect", "the model gets the text note for that image; the turn continues")
	for _, uri := range a.generatedUnreadRepeats.record(req.Command.ConversationID, req.Command.OperationID, u.uris) {
		log.WarnContext(ctx, "message: earlier generated image stays unreadable in this conversation",
			"decision_point", "generated_image_hydration", "account_id", req.Binding.AccountID,
			"conversation_id", req.Command.ConversationID, "object_uri", uri, "operations", unreadRepeatWarnAt,
			"first_cause", u.firstCause,
			"effect", "every turn of this chat sends the text note in place of that image until its stored object is readable",
			"action", "restore the object from a backup of the object store, or ignore if it was deleted on purpose; logged once per image per conversation")
	}
}
