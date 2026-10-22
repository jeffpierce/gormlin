package bridge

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

// Catalog enumeration remains a query; this is the only bridge command that
// creates a Palace database. The Store owns validation and persistence.
const SchemaPalaceDatabaseCreate = "gormlin.palace.database.create.v1"

func init() {
	schemaTable[KindCommand][SchemaPalaceDatabaseCreate] = struct{}{}
	schemaTable[KindReply][SchemaPalaceDatabaseCreate] = struct{}{}
}

func decodePalaceDatabaseCreate(raw []byte, target *seam.PalaceDatabaseCreate) error {
	if len(raw) > 1024 {
		return errors.New("Palace database creation request exceeds the allowed size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace database creation fields are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace database creation contains trailing JSON")
	}
	return nil
}

func (r *Router) routePalaceDatabaseCreate(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceDatabaseCreator == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Palace database creation is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var request seam.PalaceDatabaseCreate
		if err := decodePalaceDatabaseCreate(env.Payload, &request); err != nil {
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
			return
		}
		receipt, err := deps.PalaceDatabaseCreator.CreateDatabase(ctx, request)
		if err != nil {
			log.Warn("bridge: Palace database creation refused", "schema", env.SchemaVersion,
				"correlation_id", env.CorrelationID, "command_id", request.CommandID, "database", request.Name,
				"code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("bridge: Palace database creation completed", "schema", env.SchemaVersion,
			"correlation_id", env.CorrelationID, "command_id", receipt.CommandID,
			"database", receipt.Database.Name, "replayed", receipt.Replayed, "saved_at", receipt.SavedAt)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, receipt)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
