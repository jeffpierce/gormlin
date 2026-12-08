// Package jobs exposes the shared command-job authority to accepted tool calls.
package jobs

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "jobs"

func Handler(policy tools.Policy, service seam.CommandJobs, files FileLifecycle) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		p, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if isFileAction(p.Action) {
			if p.Action == "archived_review" || p.Action == "archived" {
				if _, _, _, err := Caller(ctx, call); err != nil {
					return tools.ToolResult{}, err
				}
			}
			return fileAction(ctx, files, p)
		}
		_, actor, origin, err := Caller(ctx, call)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if origin.Kind == "work" {
			sources, sourceOK := service.(seam.JobSourceAuthority)
			if !sourceOK {
				return tools.ToolResult{}, &Error{seam.CodeJobDenied, "accepted work Jobs authority is unavailable"}
			}
			actor, err = sources.QualifyJobActor(ctx, actor)
			if err != nil {
				return tools.ToolResult{}, err
			}
		}
		if service == nil {
			return tools.ToolResult{}, &Error{CodeUnavailable, "command jobs are unavailable"}
		}
		if p.Action == "held_results" || p.Action == "held_result_resolve" {
			if err := heldResultToolAuthority(ctx, p.Action); err != nil {
				return tools.ToolResult{}, err
			}
		}
		slog.DebugContext(ctx, "jobs tool request", "module", "jobs", "action", p.Action,
			"operation_id", actor.OperationID, "tool_call_id", actor.ToolCallID, "job_id", p.JobID)
		var result any
		switch p.Action {
		case "list":
			result, err = service.List(ctx, actor, seam.JobListQuery{PrincipalID: actor.Endpoint.PrincipalID,
				HostID: actor.Endpoint.HostID, BeforeJobID: seam.OpaqueID(p.listCursor), Limit: value(p.Limit)})
		case "status":
			var status seam.JobStatus
			status, err = service.Status(ctx, actor, p.JobTarget)
			result = status
			if err == nil {
				logReadTarget(ctx, actor, p.Action, seam.JobTarget{JobID: status.Job.JobID, JobAttemptID: status.Job.JobAttemptID}, p.JobAttemptID)
			}
		case "output":
			var page seam.JobOutputPage
			page, err = service.Output(ctx, actor, seam.JobOutputQuery{JobTarget: p.JobTarget, Cursor: p.byteCursor, MaxBytes: value(p.MaxBytes), DecodeWindowsText: true})
			var endAt *int64
			var readAhead, readBehind int64
			readAheadError, readBehindError := "", ""
			if maxBytes := value(p.MaxBytes); err == nil && maxBytes > 0 {
				// A small max_bytes can end the page inside its only
				// character; read a bounded distance further to finish it.
				if source, start, ok := unfinishedCharacter(page); ok {
					longer, lerr := service.Output(ctx, actor, seam.JobOutputQuery{JobTarget: p.JobTarget, Cursor: p.byteCursor,
						MaxBytes: min(maxBytes+lookaheadBytes, seam.JobOutputQueryBytes), DecodeWindowsText: true})
					if lerr != nil {
						readAheadError = lerr.Error()
					} else if end, ok := characterEnd(longer, source, start); ok {
						readAhead = end - page.NextCursor
						page, endAt = longer, &end
					}
				}
			}
			var before map[seam.JobOutputSource][]byte
			if start, ok := lookbehindStart(page); err == nil && ok {
				// A stream's first bytes here continue a character only if
				// its own bytes before the page start one; read them raw.
				from := max(0, start-seam.JobOutputQueryBytes)
				behind, berr := service.Output(ctx, actor, seam.JobOutputQuery{JobTarget: p.JobTarget, Cursor: from, MaxBytes: int(start - from)})
				if berr != nil {
					readBehindError = berr.Error()
				} else {
					readBehind = start - from
					before = precedingBytes(behind, from, start, []seam.JobOutputSource{seam.JobStdout, seam.JobStderr})
				}
			}
			if err == nil {
				logReadTarget(ctx, actor, p.Action, page.Coverage.JobTarget, p.JobAttemptID)
				var redacted int
				var reply outputReply
				reply, redacted = redactOutputPageEndingAt(page, endAt, before)
				reply.Alignment.ReadAheadBytes = readAhead
				result = reply
				decision, cause := "pass", "no additional credential-shaped value found in returned projection"
				if redacted > 0 || page.RedactedBytes > 0 {
					decision, cause = "redact", "command output contained credential-shaped values"
				}
				slog.InfoContext(ctx, "jobs output credential redaction evaluated",
					"module", "tools.jobs", "operation_id", actor.OperationID,
					"job_id", page.Coverage.JobID, "job_attempt_id", page.Coverage.JobAttemptID,
					"decision", decision, "cause", cause,
					"redacted_credential_values", redacted, "redacted_bytes", page.RedactedBytes,
					"redaction_context_incomplete", page.RedactionContextIncomplete, "cursor", p.byteCursor,
					// The same receipt says how the page was ended and encoded.
					"next_cursor", reply.NextCursor, "has_more", reply.HasMore, "text_parts", reply.TextParts, "binary_parts", reply.BinaryParts, "utf8_fragment_parts", reply.FragmentParts,
					"page_end", reply.Alignment.Decision, "page_end_cause", reply.Alignment.Cause,
					"moved_to_next_page_bytes", reply.Alignment.TrimmedBytes, "read_ahead_bytes", reply.Alignment.ReadAheadBytes, "read_ahead_error", readAheadError,
					"read_behind_bytes", readBehind, "read_behind_error", readBehindError, "receipt", true)
			}
		case "cancel":
			result, err = service.Cancel(ctx, seam.JobCancelCommand{JobTarget: p.JobTarget,
				CommandID: CancelCommandID(actor), Actor: actor})
		case "held_results":
			var controller seam.HeldJobResultController
			controller, _ = service.(seam.HeldJobResultController)
			if controller == nil {
				err = seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Held job result review is unavailable."}
			} else {
				result, err = controller.ListHeldJobResults(ctx, actor)
			}
		case "held_result_resolve":
			controller, ok := service.(seam.HeldJobResultController)
			if !ok {
				err = seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Held job result review is unavailable."}
			} else {
				exec := tools.ExecutionContextFrom(ctx)
				command := seam.HeldJobResultResolveCommand{ResultID: p.ResultID, Choice: p.Choice, Actor: string(exec.StandingAgentID)}
				result, err = controller.ResolveHeldJobResult(ctx, actor, command)
			}
		}
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.JSONResult(result)
	}
}

func logReadTarget(ctx context.Context, actor seam.JobControlActor, action string, target seam.JobTarget, suppliedAttempt seam.OpaqueID) {
	cause := "attempt_id_supplied"
	if suppliedAttempt == "" {
		cause = "attempt_id_omitted"
	}
	slog.DebugContext(ctx, "jobs read target resolved", "module", "jobs", "action", action,
		"operation_id", actor.OperationID, "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "cause", cause)
}

func value(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
