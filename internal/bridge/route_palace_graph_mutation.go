package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaPalaceGraphMutate = seam.SchemaPalaceGraphMutate

func init() {
	schemaTable[KindCommand][SchemaPalaceGraphMutate] = struct{}{}
	schemaTable[KindReply][SchemaPalaceGraphMutate] = struct{}{}
}

func decodePalaceGraphMutation(raw []byte, request *seam.PalaceGraphMutation) error {
	if len(raw) > 16<<10 {
		return errors.New("Palace graph mutation exceeds the allowed size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(request); err != nil {
		return errors.New("Palace graph mutation fields are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace graph mutation contains trailing JSON")
	}
	if request.Action != "link" && request.Action != "unlink" {
		return errors.New("Palace graph mutation action must be link or unlink")
	}
	if strings.TrimSpace(request.Database) == "" || request.Database != strings.TrimSpace(request.Database) {
		return errors.New("Palace graph mutation requires an explicit database")
	}
	if strings.TrimSpace(request.CommandID) == "" || len([]byte(request.CommandID)) > 128 || !utf8.ValidString(request.CommandID) {
		return errors.New("Palace graph mutation requires a bounded command_id")
	}
	if request.SourceID <= 0 || request.TargetID <= 0 || strings.TrimSpace(request.RelationType) == "" || len([]byte(request.RelationType)) > 256 || !utf8.ValidString(request.RelationType) {
		return errors.New("Palace graph mutation requires positive IDs and a bounded relation_type")
	}
	if request.Action == "link" {
		if request.Strength == nil || math.IsNaN(*request.Strength) || math.IsInf(*request.Strength, 0) || *request.Strength < 0 {
			return errors.New("link requires a finite nonnegative strength")
		}
	} else {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return errors.New("Palace graph mutation fields are invalid")
		}
		if _, supplied := fields["strength"]; supplied {
			return errors.New("unlink does not accept strength")
		}
	}
	return nil
}

func (r *Router) routePalaceGraphMutation(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceGraphMutation == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Palace relationship editing is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var request seam.PalaceGraphMutation
		if err := decodePalaceGraphMutation(env.Payload, &request); err != nil {
			r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
			return
		}
		receipt, err := deps.PalaceGraphMutation.MutateGraph(ctx, request)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("bridge: Palace graph mutation completed", "database", receipt.Database, "command_id", receipt.CommandID,
			"action", receipt.Action, "source_id", receipt.SourceID, "target_id", receipt.TargetID, "graph_revision", receipt.GraphRevision)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, receipt)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
