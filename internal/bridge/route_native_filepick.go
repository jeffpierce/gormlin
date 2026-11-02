package bridge

// route_native_filepick.go -- gormlin.native.file-pick.v1, the "operator
// override" command of the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md: the page asks the host to
// open the running OS's own GUI file chooser and receives the resolved absolute
// path the host chose to report.
//
// The page names a purpose from a closed host-owned set and nothing else. It
// never supplies, echoes or reconstructs a path, so no path in this route can
// originate in a page. Opening the picker is a read: it pins nothing, launches
// nothing, and changes no selection. Enrollment is what pins.
//
// Admission is one bounded recovery slot on the command lane, not a lane job: an
// operator may leave a modal dialog open for minutes, and the command lane's
// single drainer must stay free for chat, cancellation and diagnostics.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaNativeFilePick is the command and its reply.
const SchemaNativeFilePick = seam.SchemaNativeFilePick

// nativeFilePickDeadline bounds one opening. An operator browsing for a program
// is slow; a dialog nobody ever answers still ends.
const nativeFilePickDeadline = 10 * time.Minute

// NativeFilePickPurposeCodexExecutable is the only purpose this route defines
// today: choosing the Codex program for native enrollment.
const NativeFilePickPurposeCodexExecutable = string(seam.FilePickPurposeCodexExecutable)

// nativeFilePickPurposes is the closed purpose vocabulary. A purpose decides the
// dialog's own title and filter inside the host, so the page supplies neither.
var nativeFilePickPurposes = map[seam.FilePickPurpose]struct{}{
	seam.FilePickPurposeCodexExecutable: {},
}

// nativeFilePickProvenance is what a path from this route always is, matching the
// closed provenance set of credential-discovery.v1.md.
const nativeFilePickProvenance = seam.ProvenanceUserPicked

func init() {
	schemaTable[KindCommand][SchemaNativeFilePick] = struct{}{}
	schemaTable[KindReply][SchemaNativeFilePick] = struct{}{}
}

type (
	NativeFilePickCommand = seam.NativeFilePickCommand
	NativeFilePickReply   = seam.NativeFilePickReply
)

// routeNativeFilePick admits one picker opening.
func (r *Router) routeNativeFilePick(env Envelope, deps Deps, log *slog.Logger) {
	if !discoveryEndpointReady(deps) {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "The file chooser is unavailable for this host endpoint.", seam.RefusalDependencyUnavailable, log)
		return
	}
	if env.Kind != KindCommand {
		r.replyErrorCause(env, seam.CodeBridgeUnknownSchema, "The file chooser accepts a command message.", seam.RefusalUnknownSchema, log)
		return
	}
	var command NativeFilePickCommand
	if !decodeDiscovery(env.Payload, &command) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "The file chooser takes one command_id and one purpose.", seam.RefusalMalformedRequest, log)
		return
	}
	if command.CommandID == "" {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "The file chooser requires a command_id.", seam.RefusalMissingCoordinates, log)
		return
	}
	if _, known := nativeFilePickPurposes[command.Purpose]; !known {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "The file chooser does not define that purpose.", seam.RefusalUnknownAction, log)
		return
	}
	if deps.NativeFilePick == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "This host has no native file chooser installed.", seam.RefusalCapabilityNotWired, log)
		return
	}
	log.Info("bridge: native file-pick received", "command_id", command.CommandID, "purpose", string(command.Purpose))
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		r.runNativeFilePick(ctx, env, deps.NativeFilePick, command, log)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// runNativeFilePick opens the picker once and replies with what the operator did.
// The reply asserts only that: a cancel is reported as a cancel, never as a
// failure, and a refusal carries one closed cause instead of platform text.
func (r *Router) runNativeFilePick(ctx context.Context, env Envelope, handler NativeFilePickHandler,
	command NativeFilePickCommand, log *slog.Logger) {
	pickCtx, cancel := context.WithTimeout(ctx, nativeFilePickDeadline)
	defer cancel()
	started := time.Now()
	selection, cancelled, err := handler(pickCtx, string(command.Purpose))
	reply := NativeFilePickReply{SchemaVersion: SchemaNativeFilePick, CommandID: command.CommandID,
		Purpose: command.Purpose, Status: seam.FilePickSelected, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	switch {
	case err != nil:
		reply.Status, reply.CauseType = seam.FilePickFailed, filePickCause(err)
		if reply.CauseType == seam.RefusalCancelled {
			reply.Status, reply.CauseType = seam.FilePickCancelled, seam.RefusalUnclassified
		}
	case cancelled:
		reply.Status = seam.FilePickCancelled
	case selection.Path == "" || selection.InstallationPath == "":
		reply.Status, reply.CauseType = seam.FilePickFailed, seam.RefusalTargetNotFound
	default:
		reply.Path, reply.InstallationPath, reply.Provenance = selection.Path, selection.InstallationPath, nativeFilePickProvenance
	}
	log.Info("bridge: native file-pick observed", "command_id", command.CommandID, "purpose", string(command.Purpose),
		"status", string(reply.Status), "path", reply.Path, "installation_path", reply.InstallationPath, "provenance", string(reply.Provenance),
		"cause_type", string(reply.CauseType), "duration_ms", time.Since(started).Milliseconds())
	kind, payload := OutboundWire(KindReply, SchemaNativeFilePick, env.CorrelationID, reply)
	r.post(kind, payload, env.CorrelationID)
}

// filePickCause classifies one picker refusal. It prefers what a host typed
// error already classified (router_reply.go owns that reading), then the
// RefusalCause() a picker error carries, so this package needs no import of the
// host package that produced it. An error that classifies nothing is
// internal-error rather than silence: a surface always has one word for it.
func filePickCause(err error) seam.RefusalCause {
	if err == nil {
		return seam.RefusalUnclassified
	}
	if cause := typedRefusal(err); cause != seam.RefusalUnclassified {
		return cause
	}
	var carrier interface{ RefusalCause() seam.RefusalCause }
	if errors.As(err, &carrier) {
		if cause := carrier.RefusalCause().Wire(); cause != seam.RefusalUnclassified {
			return cause
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return seam.RefusalDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return seam.RefusalCancelled
	}
	return seam.RefusalInternalError
}
