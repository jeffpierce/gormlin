package bridge

// route_palace_maintenance.go — the transport edge for
// contracts/catalog/palace-authority-maintenance.v1.md.
//
// W-native; the quarry reached its maintenance tool through an MCP params map with
// no schema, no lane and no bounded payload, so there is nothing to port. This file
// follows route_palace_index.go's pattern exactly: one schema constant per wire
// verb, registered in the schema table for both the inbound kind and the reply, a
// strict decoder that rejects unknown and trailing fields, and one submission onto
// exactly one admission lane.
//
// The AUDIT is a query and rides the diagnostic lane; the REPAIR is a command and
// rides the command lane, because it owns bytes. A nil service is a valid unwired
// state and produces a typed route-unavailable reply — never an empty audit, which
// would read as "this database has no findings".

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceMaintenanceAudit  = "gormlin.palace.maintenance.audit.v1"
	SchemaPalaceMaintenanceRepair = "gormlin.palace.maintenance.repair.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPalaceMaintenanceAudit] = struct{}{}
	schemaTable[KindReply][SchemaPalaceMaintenanceAudit] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceMaintenanceRepair] = struct{}{}
	schemaTable[KindReply][SchemaPalaceMaintenanceRepair] = struct{}{}
}

// decodePalaceMaintenance bounds the payload and refuses unknown or trailing
// fields, so a caller cannot smuggle a field this leaf does not name past the edge.
func decodePalaceMaintenance(raw []byte, target any) error {
	if len(raw) > 64<<10 {
		return errors.New("Palace maintenance request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace maintenance request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace maintenance request contains trailing JSON.")
	}
	return nil
}

func (r *Router) routePalaceMaintenance(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceMaintenance == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank maintenance is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		var body any
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceMaintenanceAudit:
			var query seam.PalaceMaintenanceAuditQuery
			err = decodePalaceMaintenance(env.Payload, &query)
			if err == nil {
				body, err = deps.PalaceMaintenance.AuditPalace(ctx, query)
			}
		case SchemaPalaceMaintenanceRepair:
			var request seam.PalaceMaintenanceRepairRequest
			err = decodePalaceMaintenance(env.Payload, &request)
			if err == nil {
				body, err = deps.PalaceMaintenance.RepairPalace(ctx, request)
			}
		default:
			err = errors.New("unknown Palace maintenance schema")
		}
		if err != nil {
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace maintenance refused", "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
