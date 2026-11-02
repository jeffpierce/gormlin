package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// Admin's Security panel reads the live conversation grants and revokes one.
// The rules, sandboxes and egress travel on the config routes (gormlin.config.*).
const (
	SchemaPermissionGrants = seam.SchemaPermissionGrants
	SchemaPermissionRevoke = seam.SchemaPermissionRevoke
)

// PermissionGrants is the live grant table.
type PermissionGrants interface {
	Grants() []toolperm.Grant
	Revoke(id string) error
}

func init() {
	schemaTable[KindQuery][SchemaPermissionGrants] = struct{}{}
	schemaTable[KindCommand][SchemaPermissionRevoke] = struct{}{}
	schemaTable[KindReply][SchemaPermissionGrants] = struct{}{}
	schemaTable[KindReply][SchemaPermissionRevoke] = struct{}{}
}

type (
	PermissionRevokeCommand = seam.PermissionRevokeCommand
	PermissionGrantsReply   = seam.PermissionGrantsReply
)

func (r *Router) routePermissions(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Permissions == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Permission grants are unavailable.", log)
		return
	}
	var revoke PermissionRevokeCommand
	if env.SchemaVersion == SchemaPermissionRevoke {
		decoder := json.NewDecoder(bytes.NewReader(env.Payload))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&revoke) != nil || decoder.Decode(new(any)) != io.EOF || revoke.GrantID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "A revoke names one grant_id.", log)
			return
		}
	} else if len(bytes.TrimSpace(env.Payload)) > 0 && string(bytes.TrimSpace(env.Payload)) != "{}" {
		r.replyError(env, seam.CodeProtocolUnqualified, "Grant read takes no parameters.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == SchemaPermissionRevoke {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		_, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if env.SchemaVersion == SchemaPermissionRevoke {
			if err := deps.Permissions.Revoke(revoke.GrantID); err != nil {
				log.Warn("permission revoke refused", "module", "bridge", "receipt", true, "grant_id", revoke.GrantID, "cause", err.Error())
				r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
				return
			}
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, PermissionGrantsReply{Grants: deps.Permissions.Grants()})
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
