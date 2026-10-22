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

const (
	SchemaPalaceMemoryQuery  = "gormlin.palace.memory.query.v1"
	SchemaPalaceMemoryGet    = "gormlin.palace.memory.get.v1"
	SchemaPalaceMemoryMutate = "gormlin.palace.memory.mutate.v1"
)

func init() {
	for _, schema := range []string{SchemaPalaceMemoryQuery, SchemaPalaceMemoryGet} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindCommand][SchemaPalaceMemoryMutate] = struct{}{}
	schemaTable[KindReply][SchemaPalaceMemoryMutate] = struct{}{}
}

func decodePalaceMemory(raw []byte, target any) error {
	limit := 768 << 10
	if _, mutation := target.(*seam.PalaceMemoryMutation); mutation {
		limit = seam.PalaceMemoryMaxJSONBytes
	}
	if len(raw) > limit {
		return errors.New("Memory request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Memory request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Memory request contains trailing JSON.")
	}
	return nil
}

func (r *Router) routePalaceMemory(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceMemory == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var body any
		var err error
		var database, command string
		var id int64
		switch env.SchemaVersion {
		case SchemaPalaceMemoryQuery:
			var q seam.PalaceMemoryQuery
			if err = decodePalaceMemory(env.Payload, &q); err == nil {
				database = q.Database
				body, err = deps.PalaceMemory.QueryMemories(ctx, q)
			}
		case SchemaPalaceMemoryGet:
			var q struct {
				Database string `json:"database"`
				MemoryID int64  `json:"memory_id"`
			}
			if err = decodePalaceMemory(env.Payload, &q); err == nil {
				database, id = q.Database, q.MemoryID
				body, err = deps.PalaceMemory.ReadMemory(ctx, q.Database, q.MemoryID)
			}
		case SchemaPalaceMemoryMutate:
			var q seam.PalaceMemoryMutation
			if err = decodePalaceMemory(env.Payload, &q); err == nil {
				database, command, id = q.Database, q.CommandID, q.Memory.ID
				log.Info("bridge: Palace memory mutation decoded", "database", database, "memory_id", id, "command_id", command, "payload_bytes", len(env.Payload), "content_bytes", len(q.Memory.Content))
				var receipt seam.PalaceMemoryReceipt
				receipt, err = deps.PalaceMemory.MutateMemory(ctx, q)
				body = receipt
				if err == nil {
					id = receipt.Memory.ID
				}
			}
		}
		if err != nil {
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace memory refused", "database", database, "memory_id", id, "command_id", command, "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		log.Info("bridge: Palace memory completed", "database", database, "memory_id", id, "command_id", command, "schema", env.SchemaVersion)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
