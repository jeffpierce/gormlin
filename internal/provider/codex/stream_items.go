package codex

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnExit is a terminal return from a loop helper: either a protocol failure
// that already framed message.failed, or a sink error.
type turnExit struct {
	out seam.DispatchOutcome
	err error
}

func (e turnEmitter) exit(err error) *turnExit {
	return &turnExit{out: seam.DispatchOutcome{ProviderSession: e.session, Usage: e.signals.usage, Evidence: *e.evidence}, err: err}
}

func (e turnEmitter) protocol(kind string, err error) *turnExit {
	out, failure := e.a.protocolFailure(e.session, e.sink, e.seq, e.messageID, kind, err)
	return &turnExit{out: out, err: failure}
}

func (e turnEmitter) startNativeItem(native *nativeToolTracker, msg InboundMessage) *turnExit {
	var p itemNotificationParams
	if err := decodeNotification(msg.Params, &p); err != nil {
		return e.protocol("item_started_unqualified", err)
	}
	projection, supported, err := projectNativeItem(p.Item, native.nextIndex, false)
	if err != nil {
		kind, itemID := nativeNotificationIdentity(msg)
		logNativeObservation(e.log.With("projection_cause", err.Error()), e.session, msg.Method, "malformed", itemID, kind, *e.seq, nil, nil, "rejected")
		e.record("native_tool_malformed")
		return nil
	}
	if !supported {
		if projection.kind == itemTypeContextCompaction {
			if err := e.startCompaction(projection.id); err != nil {
				return e.exit(fmt.Errorf("codex: emit compaction status: %w", err))
			}
		} else if !isKnownNonToolItem(projection.kind) {
			logNativeObservation(e.log, e.session, msg.Method, "unsupported", projection.id, projection.kind, *e.seq, nil, nil, "ignored")
			e.record("native_item_unsupported:" + projection.kind)
		}
		return nil
	}
	if state, _ := native.start(projection.id, projection.kind); state != "" {
		logNativeObservation(e.log, e.session, msg.Method, state, projection.id, projection.kind, *e.seq, nil, nil, "rejected")
		e.record("native_tool_" + state)
		return nil
	}
	itemID := projection.id
	if err := e.a.emitToolStarted(e.sink, e.seq, e.messageID, projection.call, &itemID, nativeStartedDelta(projection.call)); err != nil {
		return e.exit(fmt.Errorf("codex: emit tool.started: %w", err))
	}
	logNativeObservation(e.log, e.session, msg.Method, projection.status, projection.id, projection.kind, *e.seq-1, nil, nil, "complete")
	return nil
}

func (e turnEmitter) completeNativeItem(native *nativeToolTracker, reports *assistantReportTracker, msg InboundMessage) *turnExit {
	var p itemNotificationParams
	if err := decodeNotification(msg.Params, &p); err != nil {
		return e.protocol("item_completed_unqualified", err)
	}
	projection, supported, err := projectNativeItem(p.Item, native.nextIndex, true)
	if err != nil {
		kind, itemID := nativeNotificationIdentity(msg)
		logNativeObservation(e.log.With("projection_cause", err.Error()), e.session, msg.Method, "malformed", itemID, kind, *e.seq, nil, nil, "rejected")
		e.record("native_tool_malformed")
		return nil
	}
	if !supported {
		return e.completeNonToolItem(reports, msg, projection, p)
	}
	if projection.kind == itemTypeCommandExecution {
		logNativeOutputDecision(e.log, e.session, msg.Method, projection.status, projection.id, *e.seq,
			projection.outputState, projection.outputBytes)
		delete(e.signals.output, projection.id)
	}
	missingStart := !native.has(projection.id)
	state, index := native.complete(projection.id, projection.kind)
	if state != "" {
		logNativeObservation(e.log, e.session, msg.Method, state, projection.id, projection.kind, *e.seq, projection.durationMS, projection.exitCode, "rejected")
		e.record("native_tool_" + state)
		return nil
	}
	projection.call.Index = index
	if missingStart {
		// Some native items (image views, searches) can arrive completed only;
		// the card is opened here so the action is still visible and recorded.
		logNativeObservation(e.log, e.session, msg.Method, "missing_start", projection.id, projection.kind, *e.seq, projection.durationMS, projection.exitCode, "complete_without_start")
		if !extraNativeKind(projection.kind) {
			e.record("native_tool_missing_start")
		}
		itemID := projection.id
		if extraNativeKind(projection.kind) {
			if err := e.a.emitToolStarted(e.sink, e.seq, e.messageID, projection.call, &itemID, nativeStartedDelta(projection.call)); err != nil {
				return e.exit(fmt.Errorf("codex: emit tool.started: %w", err))
			}
		}
	}
	if projection.durationInvalid {
		logNativeObservation(e.log, e.session, msg.Method, "invalid_duration", projection.id, projection.kind, *e.seq, nil, projection.exitCode, "duration_unobserved")
		e.record("native_tool_duration_unobserved")
	}
	if projection.exitContradiction {
		logNativeObservation(e.log, e.session, msg.Method, "status_exit_contradiction", projection.id, projection.kind, *e.seq, projection.durationMS, projection.exitCode, "error_result")
		e.record("native_tool_status_exit_contradiction")
	}
	for _, unsupported := range projection.unsupportedKinds {
		e.record("native_tool_content_unsupported:" + unsupported)
	}
	itemID := projection.id
	if err := e.a.emitToolCompleted(e.sink, e.seq, e.messageID, projection.result, &itemID, nativeCompletedDelta(projection.result)); err != nil {
		return e.exit(fmt.Errorf("codex: emit tool.completed: %w", err))
	}
	logNativeObservation(e.log, e.session, msg.Method, projection.status, projection.id, projection.kind, *e.seq-1, projection.durationMS, projection.exitCode, "complete")
	if projection.kind == itemTypeImageGeneration {
		if err := e.recordImageGeneration(p.Item, projection.id); err != nil {
			return e.exit(fmt.Errorf("codex: emit generated image: %w", err))
		}
	}
	if projection.kind == itemTypeFileChange {
		e.log.Info("codex: native file change recorded", e.coordinates("item_id", projection.id, "status", projection.status,
			"tool", projection.call.Name)...)
	}
	*e.evidence = append(*e.evidence, seam.Evidence{
		Source: "codex.app-server", ProviderStatus: "item/completed:" + projection.kind, RedactionStatus: "redacted",
	})
	return nil
}

func (e turnEmitter) completeNonToolItem(reports *assistantReportTracker, msg InboundMessage, projection nativeProjection, p itemNotificationParams) *turnExit {
	switch projection.kind {
	case "agentMessage":
		if completed, valid := reports.complete(p.Item); valid && completed != nil {
			if !completed.streamed || completed.phase != "" {
				if err := e.a.emitCompletedAssistantItem(e.sink, e.seq, e.messageID, completed); err != nil {
					return e.exit(err)
				}
			}
			if !completed.streamed {
				reports.emitted(*completed)
			}
		}
	case "reasoning":
		if err := e.completeReasoning(p.Item); err != nil {
			return e.exit(fmt.Errorf("codex: emit reasoning: %w", err))
		}
	case itemTypeContextCompaction:
		if err := e.finishCompaction(projection.id); err != nil {
			return e.exit(fmt.Errorf("codex: emit compaction status: %w", err))
		}
	}
	appendNativeContextCompactionEvidence(e.log, e.session, msg, projection.kind, projection.id, e.evidence)
	if !isKnownNonToolItem(projection.kind) {
		logNativeObservation(e.log, e.session, msg.Method, "unsupported", projection.id, projection.kind, *e.seq, nil, nil, "ignored")
		e.record("native_item_unsupported:" + projection.kind)
	}
	return nil
}

func (e turnEmitter) progressNativeItem(native *nativeToolTracker, msg InboundMessage) *turnExit {
	var p nativeToolProgressParams
	if err := decodeNotification(msg.Params, &p); err != nil {
		return e.protocol("mcp_tool_progress_unqualified", err)
	}
	kind := itemTypeMCPToolCall
	if msg.Method == notifyCommandOutputDelta {
		kind = itemTypeCommandExecution
	}
	if !native.has(p.ItemID) {
		logNativeObservation(e.log, e.session, msg.Method, "missing_start", p.ItemID, kind, *e.seq, nil, nil, "progress_rejected")
		e.record("native_tool_progress_missing_start")
		return nil
	}
	note := e.signals.progressNote(p.ItemID, kind, p.Message, p.Delta, time.Now())
	if note == "" {
		return nil
	}
	delta := seam.TextContent(note)
	itemID := p.ItemID
	if err := e.a.emitToolProgress(e.sink, e.seq, e.messageID, &itemID, note, &delta); err != nil {
		return e.exit(fmt.Errorf("codex: emit tool.progress: %w", err))
	}
	logNativeObservation(e.log, e.session, msg.Method, "progress", p.ItemID, kind, *e.seq-1, nil, nil, "complete")
	return nil
}
