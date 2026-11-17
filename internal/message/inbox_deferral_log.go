package message

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxDeferrals remembers the cause each conversation's queued input is
// waiting on, so the wait is reported when it begins and when its cause
// changes rather than on every attempt.
var inboxDeferrals = struct {
	sync.Mutex
	cause map[seam.OpaqueID]string
}{cause: make(map[seam.OpaqueID]string)}

// noteInboxDeferral records the outcome of one activation attempt. A new or
// changed cause is a WARN; a repeat of the same cause is DEBUG; an attempt
// that succeeds after a wait is an INFO naming the cause that ended.
func noteInboxDeferral(log *slog.Logger, conversation seam.OpaqueID, message, effect string, err error) {
	cause := ""
	if err != nil {
		cause = typedCauseType(err)
	}
	inboxDeferrals.Lock()
	previous := inboxDeferrals.cause[conversation]
	if cause == "" {
		delete(inboxDeferrals.cause, conversation)
	} else {
		inboxDeferrals.cause[conversation] = cause
	}
	inboxDeferrals.Unlock()
	switch {
	case cause == "" && previous != "":
		log.Info("message: inbox activation resumed", "module", "message", "conversation_id", conversation, "previous_cause", previous)
	case cause == "":
	case cause != previous:
		log.Warn(message, "effect", effect, "module", "message", "conversation_id", conversation, "cause", cause)
	default:
		log.Log(context.Background(), slog.LevelDebug, message, "effect", effect, "module", "message", "conversation_id", conversation, "cause", cause, "repeat", true)
	}
}
