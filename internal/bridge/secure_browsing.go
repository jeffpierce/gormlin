package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/sso"
)

const SchemaSecureBrowsing = sso.SchemaSecureBrowsing

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaSecureBrowsing] = struct{}{}
	}
}

// SecureBrowsingAdmin is the Admin surface of the identity authority (sso.Authority).
type SecureBrowsingAdmin interface {
	View(commandID seam.OpaqueID) sso.Reply
	Save(ctx context.Context, settings sso.Settings) error
	SignIn(ctx context.Context) error
	CancelSignIn(reason string)
	SignOut(ctx context.Context, reason string)
}

// routeSecureBrowsing serves Admin: a "read" query, and "save", "sign_in",
// "cancel_sign_in" or "sign_out" commands. A refusal replies with its exact
// cause; the view after any accepted command is the reply.
func (r *Router) routeSecureBrowsing(env Envelope, deps Deps, log *slog.Logger) {
	if deps.SecureBrowsing == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Secure browsing is unavailable.", log)
		return
	}
	var request sso.Request
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Secure browsing requires a read, save, sign_in, cancel_sign_in or sign_out action.", log)
		return
	}
	write := request.Action != sso.ActionRead
	switch request.Action {
	case sso.ActionRead, sso.ActionSave, sso.ActionSignIn, sso.ActionCancelSignIn, sso.ActionSignOut:
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Secure browsing requires a read, save, sign_in, cancel_sign_in or sign_out action.", log)
		return
	}
	if env.Kind == KindQuery && write || env.Kind == KindCommand && !write || request.Action == sso.ActionSave && request.Settings == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "The secure browsing action does not match its request kind.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if write {
		lane = seam.LaneCommand
	}
	if request.Action == sso.ActionCancelSignIn {
		lane = seam.LaneCancel
	}
	accepted, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		var err error
		switch request.Action {
		case sso.ActionSave:
			err = deps.SecureBrowsing.Save(ctx, *request.Settings)
		case sso.ActionSignIn:
			err = deps.SecureBrowsing.SignIn(ctx)
		case sso.ActionCancelSignIn:
			deps.SecureBrowsing.CancelSignIn("cancelled_by_operator")
		case sso.ActionSignOut:
			deps.SecureBrowsing.SignOut(ctx, "operator")
		}
		if err != nil {
			log.Warn("sso: admin request refused", "module", string(seam.ModuleSSO), "action", string(request.Action),
				"command_id", string(request.CommandID), "error", err.Error())
			code := seam.CodeConfigInvalid
			if request.Action == sso.ActionSignIn {
				code = seam.CodeAuthRejected
			}
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, SchemaSecureBrowsing, env.CorrelationID, deps.SecureBrowsing.View(request.CommandID))
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
