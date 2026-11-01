package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceDatabases = "gormlin.palace.databases.v1"
	SchemaPalaceRecent    = "gormlin.palace.recent.v1"
	SchemaPalaceSet       = "gormlin.palace.set.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPalaceDatabases] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceRecent] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceSet] = struct{}{}
	schemaTable[KindReply][SchemaPalaceDatabases] = struct{}{}
	schemaTable[KindReply][SchemaPalaceRecent] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSet] = struct{}{}
}

func (r *Router) routePalace(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Palace == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var body any
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceDatabases:
			var databases []seam.PalaceDatabase
			var defaultDatabase string
			databases, defaultDatabase, err = deps.Palace.Databases(ctx)
			body = map[string]any{"databases": databases, "default_database": defaultDatabase}
		case SchemaPalaceRecent:
			var q struct {
				Database string `json:"database"`
				Limit    int    `json:"limit"`
			}
			if err = json.Unmarshal(env.Payload, &q); err == nil {
				var memories []seam.PalaceMemory
				memories, err = deps.Palace.Recent(ctx, q.Database, q.Limit)
				body = map[string]any{"database": q.Database, "memories": memories}
			}
		case SchemaPalaceSet:
			body, err = legacyPalaceSet(ctx, env, deps, log)
		default:
			err = seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Unknown Memory Bank query."}
		}
		if err != nil {
			logRefusalContext(log, "bridge: Memory Bank refused", err, seam.CodeRouteUnavailable, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable), "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// legacyPalaceSet widens the legacy gormlin.palace.set.v1 write to the operator
// memory contract (contracts/catalog/palace-memory-operator.v1.md): strict
// bounded decoding, the same text and metadata caps, an explicit catalogued
// database, compare-and-set against the version the caller observed, and one
// durable native receipt. Legacy compatibility is not authority to overwrite
// stale data or to fabricate a missing update target, so the write goes through
// the same PalaceMemoryService the operator surface uses instead of the
// unchecked store path; without that owner the legacy write stays unavailable
// rather than silently taking the uncapped route.
func legacyPalaceSet(ctx context.Context, env Envelope, deps Deps, log *slog.Logger) (any, error) {
	if deps.PalaceMemory == nil {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Memory Bank writes are unavailable."}
	}
	var q struct {
		Database string            `json:"database"`
		Memory   seam.PalaceMemory `json:"memory"`
	}
	if err := decodeLegacyPalaceSet(env.Payload, &q); err != nil {
		return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: err.Error()}
	}
	database := q.Database
	if database == "" {
		// The host resolves its own current default; the write target that
		// reaches the owner is always an explicit catalogued name.
		_, observed, err := deps.Palace.Databases(ctx)
		if err != nil || observed == "" {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "No Memory Bank database is available."}
		}
		database = observed
	}
	commandID := legacyPalaceCommandID(env.CorrelationID)
	if commandID == "" {
		return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "The Memory Bank write has no command identity."}
	}
	mutation := seam.PalaceMemoryMutation{CommandID: commandID, Database: database, Action: "save",
		ExpectedUpdatedAt: q.Memory.UpdatedAt, Memory: q.Memory}
	log.Info("bridge: legacy Memory Bank set admitted", "schema", env.SchemaVersion, "database", database,
		"memory_id", q.Memory.ID, "command_id", commandID, "observed_version", q.Memory.UpdatedAt,
		"payload_bytes", len(env.Payload), "content_bytes", len(q.Memory.Content))
	receipt, err := deps.PalaceMemory.MutateMemory(ctx, mutation)
	if err != nil {
		return nil, err
	}
	log.Info("bridge: legacy Memory Bank set applied", "schema", env.SchemaVersion, "database", receipt.Database,
		"memory_id", receipt.Memory.ID, "command_id", receipt.CommandID, "result_version", receipt.Memory.UpdatedAt,
		"saved_at", receipt.SavedAt)
	return receipt.Memory, nil
}

// legacyPalaceCommandID derives the bounded durable command identity from the
// envelope's correlation identity, so a redelivered identical envelope replays
// its original receipt while a different payload at that key conflicts.
func legacyPalaceCommandID(correlationID string) string {
	if correlationID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(correlationID))
	return "gormlin.palace.set.v1." + hex.EncodeToString(sum[:])
}

// decodeLegacyPalaceSet keeps the ordinary MaxRawMessageBytes allowance for this
// schema; only gormlin.palace.memory.mutate.v1 receives the larger raw bridge
// allowance for retained large-record editing.
func decodeLegacyPalaceSet(raw []byte, target any) error {
	if len(raw) > MaxRawMessageBytes {
		return errors.New("Memory Bank write exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Memory Bank write fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Memory Bank write contains trailing JSON.")
	}
	return nil
}
