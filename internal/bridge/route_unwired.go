package bridge

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type unwiredRouteOwner string

func (e unwiredRouteOwner) Error() string { return string(e) }

func (r *Router) replyUnwired(env Envelope, cause string, log *slog.Logger) {
	if env.Kind == KindCommand {
		r.replyError(env, seam.CodeRouteUnavailable, cause, log)
		return
	}
	attrs := refusalReplyAttrs(env, seam.CodeRouteUnavailable, cause, seam.RefusalUnclassified, "")
	attrs = append(attrs, "cause", cause, "receipt", true)
	log.Warn("bridge: reply error", attrs...)
	r.replyUnwiredMessage(env)
}

func (r *Router) replyUnwiredMessage(env Envelope) {
	kind, payload := ErrorReplyCauseDetail(env.CorrelationID, seam.CodeRouteUnavailable,
		"Could not complete this request.", seam.RefusalUnclassified, "", env)
	r.post(kind, payload, env.CorrelationID)
}
