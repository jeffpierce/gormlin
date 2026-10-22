package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceInstructionCapture = "gormlin.palace.instruction.capture.v1"
	SchemaPalaceInstructionResolve = "gormlin.palace.instruction.resolve.v1"
	maxPalaceInstructionPayload    = 16 << 10
)

func init() {
	schemaTable[KindCommand][SchemaPalaceInstructionCapture] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceInstructionResolve] = struct{}{}
	schemaTable[KindReply][SchemaPalaceInstructionCapture] = struct{}{}
	schemaTable[KindReply][SchemaPalaceInstructionResolve] = struct{}{}
}

func decodePalaceInstruction(raw []byte, target any) error {
	if len(raw) > maxPalaceInstructionPayload {
		return errors.New("Palace instruction payload exceeds the bounded limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request contains trailing JSON")
	}
	return nil
}

func (r *Router) routePalaceInstructions(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceInstructions == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Palace instructions are unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var body seam.PalaceInstructionSnapshot
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceInstructionCapture:
			var capture seam.PalaceInstructionCapture
			if err = decodePalaceInstruction(env.Payload, &capture); err == nil {
				body, err = deps.PalaceInstructions.CaptureInstruction(ctx, capture)
			}
		case SchemaPalaceInstructionResolve:
			var ref seam.PalaceInstructionRef
			if err = decodePalaceInstruction(env.Payload, &ref); err == nil {
				body, err = deps.PalaceInstructions.ResolveInstruction(ctx, ref)
			}
		default:
			err = seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Unknown Palace instruction schema."}
		}
		if err != nil {
			log.Warn("bridge: Palace instruction failed", "schema", env.SchemaVersion, "error_type", fmt.Sprintf("%T", err), "error", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("bridge: Palace instruction completed", "schema", env.SchemaVersion, "database", body.Reference.Database, "memory_id", body.Reference.MemoryID, "digest", body.Reference.Digest, "outcome", "completed")
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
