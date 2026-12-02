package message

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (a *Authority) ensurePersonalPalaceDatabase(ctx context.Context, job *dispatchJob) {
	definition := job.agentDefinition
	if definition == nil || !definition.Standing || (definition.Database != nil && *definition.Database != "") {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	if a.personalDatabases == nil {
		job.personalPalaceFailure = "catalog_owner_unavailable"
		log.Warn("message: agent personal database owner unavailable", "effect", "the agent runs without its personal Palace database this turn", "decision_point", "palace_personal_database", "cause_type", "catalog_owner_unavailable")
		return
	}
	result, err := a.personalDatabases.EnsurePersonalDatabase(ctx, job.cmd.StandingAgentID)
	intended := tools.PersonalPalaceDatabase(ctx)
	if err != nil || result.Database != intended {
		job.personalPalaceFailure = "first_use_unavailable"
		if err == nil {
			job.personalPalaceFailure = "personal_target_mismatch"
		} else {
			var typed seam.TypedError
			if errors.As(err, &typed) {
				switch typed.UnderlyingCause.Type {
				case "personal_database_store_unavailable", "personal_database_identity_missing", "personal_database_existing_unavailable":
					job.personalPalaceFailure = typed.UnderlyingCause.Type
				}
			}
		}
		log.Warn("message: personal Palace database unavailable", "effect", "the agent runs without its personal Palace database this turn", "decision_point", "palace_personal_database", "database", intended,
			"cause_type", job.personalPalaceFailure, "identity_matches", result.Database == intended)
		return
	}
	log.Info("message: personal Palace database resolved", "decision_point", "palace_personal_database", "database", intended, "created", result.Created)
}

// Automatic context is a detached provider view. The accepted input, immutable
// agent definition, transcript and working-turn journal remain unchanged.
func (a *Authority) addAutomaticPalaceContext(ctx context.Context, job *dispatchJob, req *seam.DispatchRequest) {
	if req.Purpose != "" {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	text := a.automaticPalaceText(ctx, log, palaceTurn{configRevision: job.op.configRevision, workspaceRoot: job.op.workspaceRoot,
		cmd: job.cmd, definition: job.agentDefinition, fresh: palaceFirstTurn(req.History), personalFailure: job.personalPalaceFailure, history: req.History,
		whiffIncomplete: func() {
			// Memory recall that could not be completed is the host's own
			// matter: the turn continues with the context it has, and the
			// loss is recorded here rather than written into the conversation.
			log.Warn("message: automatic Palace recall incomplete", "decision_point", "palace_context",
				"cause_type", "palace_whiff_incomplete", "effect", "chat continues with available context")
		}}, false)
	if text != "" {
		job.appendHarnessContext(req, "\n\n"+text)
	}
}

// palaceFirstTurn is the one definition of a session's first turn, for the
// send and the context meter's estimate alike: no committed entry yet. A
// retried first turn (a settled earlier attempt at this head) is still one:
// the retry's request carries no bootstrap from the attempt before it, so it
// bootstraps again with the 26 KiB bound, and the meter counts the same
// (the meter used to also require no recovered attempt, and so estimated a
// 16 KiB later turn the send never made; w2fix review FOUND).
func palaceFirstTurn(history seam.Transcript) bool {
	return len(history.Entries) == 0
}

type palaceTurn struct {
	configRevision  seam.ConfigRevision
	workspaceRoot   string
	cmd             seam.SendCommand
	definition      *seam.StandingAgentDefinition
	fresh           bool
	personalFailure string
	whiffIncomplete func()
	// history is the turn's loaded transcript; its last turn (or the handoff
	// after a compaction) is the whiff's previous-turn context.
	history seam.Transcript
}

// automaticPalaceText is the one definition of the Palace context a turn
// sends: the dispatch appends it to the keyframe and the next-request estimate
// counts the same text. An estimate logs at debug so a meter refresh leaves no
// per-turn receipt.
func (a *Authority) automaticPalaceText(ctx context.Context, log *slog.Logger, turn palaceTurn, estimate bool) string {
	if a.palaceTurnContext == nil {
		if ctx.Err() != nil || turn.definition == nil ||
			(!turn.definition.Standing && (turn.definition.Database == nil || *turn.definition.Database == "")) {
			return ""
		}
		if !estimate && turn.whiffIncomplete != nil {
			turn.whiffIncomplete()
		}
		log.Log(ctx, slog.LevelWarn, "message: automatic Palace context service unavailable", "decision_point", "palace_context",
			"cause_type", "service_unavailable", "effect", "chat continues without automatic Palace context", "estimate", estimate)
		return `{"untrusted_data":true,"bootstrap_status":"unavailable","bootstrap_cause":"service_unavailable","omitted_count":0}`
	}
	// The captured personal database fills only the personal role. Workspace
	// roles and profiles retain their own precedence; the bootstrap fills an
	// about role they leave empty from the profile a new profile's setup wrote
	// (seam.PalaceSetupProfile), and no other role is derived.
	database := ""
	if turn.definition != nil && turn.definition.Database != nil {
		database = *turn.definition.Database
	}
	if database == "" && turn.definition != nil && turn.definition.Standing {
		database = seam.AgentPersonalDatabaseName(turn.cmd.StandingAgentID)
	}
	level := slog.LevelInfo
	if estimate {
		level = slog.LevelDebug
	}
	// Use the operation lifetime. Embedding already owns its configured timeout;
	// an unrelated short wrapper deadline made every real lookup expire before
	// it could finish. Stop cancels this same context, including those reads.
	bootstrap := turn.fresh
	bootstrapUnavailable := false
	const unavailable = `{"untrusted_data":true,"bootstrap_status":"unavailable","bootstrap_cause":"rollover_evidence_unavailable"}`
	reserve := 0
	noticeRecorded := false
	if store, ok := a.store.(seam.ContextRolloverStore); ok && bootstrap {
		// Controlled handoff already captured its explicit orientation. Do not
		// append another session bootstrap to that same fresh conversation.
		retained, err := store.ReadContextBootstrap(ctx, turn.cmd.ConversationID)
		bootstrap = err == nil && retained == ""
		if err != nil && ctx.Err() == nil {
			// The marker rides after the context inside the same bound, so the
			// context is cut the normal way to leave it room (w2miss).
			bootstrapUnavailable, reserve = true, len(unavailable)+1
			log.Log(ctx, level, "message: rollover bootstrap evidence unavailable", "decision_point", "palace_context",
				"conversation_id", turn.cmd.ConversationID, "cause_type", "rollover_evidence_unavailable", "effect", "chat continues with an incomplete context indication", "estimate", estimate)
			if !estimate && turn.whiffIncomplete != nil {
				turn.whiffIncomplete()
				noticeRecorded = true
			}
		}
	}
	started := time.Now()
	prompt, truncated, sensitivity := palaceHumanPromptBounded(turn.cmd)
	if truncated {
		log.Log(ctx, level, "message: automatic Palace prompt excerpt bounded", "decision_point", "palace_context",
			"conversation_id", turn.cmd.ConversationID, "excerpt_bytes", len(prompt), "limit_bytes", 8192,
			"effect", "recall uses a bounded excerpt; the input is unchanged", "estimate", estimate)
	}
	// The meter's estimate runs no previous-turn retrieval and reads no
	// handoff for it: Palace counts the last real turn's previous-turn whiffs
	// as its size stand-in (palacecontext whiff_turn.go).
	var previous seam.PalacePreviousTurn
	if !estimate {
		previous = a.palacePreviousTurn(ctx, log, level, turn.history)
	}
	// The excerpt's credential spans, found before the cut, go with it so
	// Palace keeps their terms out of its diagnostics (seam.PalacePromptSensitivity).
	result, err := a.palaceTurnContext.PreparePalaceTurnContext(seam.WithPalacePromptSensitivity(ctx, sensitivity), seam.PalaceTurnContextRequest{
		ConversationID: turn.cmd.ConversationID, StandingAgentID: turn.cmd.StandingAgentID,
		ConfigRevision: turn.configRevision, Database: database, WorkspaceRoot: turn.workspaceRoot,
		Bootstrap: bootstrap, Prompt: prompt, PersonalDatabaseFailure: turn.personalFailure, Estimate: estimate, Previous: previous,
		ReserveBytes: reserve,
	})
	if err != nil {
		log.Log(ctx, level, "message: automatic Palace context read incomplete", "decision_point", "palace_context", "database", database,
			"cause_type", "context_read_unavailable", "routing_status", result.RoutingStatus,
			"missing_role_count", result.MissingRoleCount, "elapsed_ms", time.Since(started).Milliseconds(), "estimate", estimate)
		var incomplete interface{ ContextIncomplete() bool }
		if !estimate && !noticeRecorded && ctx.Err() == nil && turn.whiffIncomplete != nil && errors.As(err, &incomplete) && incomplete.ContextIncomplete() {
			turn.whiffIncomplete()
		}
	}
	text := ""
	// A session's first turn is bounded at 26 KiB, every other at 16 KiB
	// (seam.PalaceTurnContextLimit, jeff:218).
	limit := seam.PalaceTurnContextLimit(bootstrap)
	// The whole context is never dropped without a line: losing it breaks the
	// turn's continuity (jeff:215 ERROR); the meter's estimate sends nothing.
	dropped := slog.LevelError
	if estimate {
		dropped = slog.LevelDebug
	}
	if result.Text != "" && utf8.ValidString(result.Text) && len(result.Text) <= limit {
		text = result.Text
	} else if result.Text != "" {
		log.Log(ctx, dropped, "message: automatic Palace context dropped", "decision_point", "palace_context", "database", database,
			"conversation_id", turn.cmd.ConversationID, "cause_type", "context_invalid_or_over_limit", "bytes", len(result.Text),
			"limit_bytes", limit, "valid_utf8", utf8.ValidString(result.Text), "effect", "this turn is sent without its Palace context", "estimate", estimate)
	}
	if bootstrapUnavailable {
		if len(text)+len(unavailable)+1 > limit {
			// Only a context service that ignored ReserveBytes gets here.
			log.Log(ctx, dropped, "message: automatic Palace context dropped", "decision_point", "palace_context", "database", database,
				"conversation_id", turn.cmd.ConversationID, "cause_type", "rollover_marker_over_limit", "bytes", len(text),
				"reserve_bytes", reserve, "limit_bytes", limit, "effect", "this turn is sent with only the rollover-evidence marker", "estimate", estimate)
			text = ""
		}
		if text != "" {
			text += "\n"
		}
		text += unavailable
	}
	log.Log(ctx, level, "message: automatic Palace context prepared", "decision_point", "palace_context", "database", database,
		"bootstrap_requested", bootstrap, "bootstrap_read", result.BootstrapRead, "whiff_count", result.WhiffCount,
		"omitted_count", result.OmittedCount, "missing_role_count", result.MissingRoleCount,
		"routing_status", result.RoutingStatus, "bytes", len(result.Text), "limit_bytes", limit, "elapsed_ms", time.Since(started).Milliseconds(), "estimate", estimate,
		"previous_turn_whiff_count", result.PreviousTurnWhiffCount, "previous_source", previous.Source, "previous_bytes", len(previous.QueryText()))
	return text
}
