package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindCommand][seam.SchemaFileOpen] = struct{}{}
	schemaTable[KindReply][seam.SchemaFileOpen] = struct{}{}
}

// routeFileOpen carries out the person's click on a local file link. Launching
// an editor is a command; reading a document or image to show it, or resolving
// its file: URL, is a read and stays off the command lane.
func (r *Router) routeFileOpen(env Envelope, deps Deps, log *slog.Logger) {
	if deps.FileOpen == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Opening local files is unavailable.", log)
		return
	}
	var command seam.FileOpenCommand
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed file open request.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if command.Mode == seam.FileOpenEditor {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		reply := deps.FileOpen.OpenFile(ctx, command)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
