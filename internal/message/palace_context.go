package message

import (
	"context"
	"log/slog"
	"strings"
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
		log.Warn("message: agent personal database owner unavailable", "effect", "the agent runs without its personal Palace database this turn", "decision_point", "palace_personal_database", "cause_type", "catalog_owner_unavailable")
		return
	}
	result, err := a.personalDatabases.EnsurePersonalDatabase(ctx, job.cmd.StandingAgentID)
	intended := tools.PersonalPalaceDatabase(ctx)
	if err != nil || result.Database != intended {
		log.Warn("message: personal Palace database unavailable", "effect", "the agent runs without its personal Palace database this turn", "decision_point", "palace_personal_database", "database", intended,
			"cause_type", "first_use_unavailable", "identity_matches", result.Database == intended)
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
		cmd: job.cmd, definition: job.agentDefinition, fresh: len(req.History.Entries) == 0}, false)
	if text != "" {
		job.appendHarnessContext(req, "\n\n"+text)
	}
}

type palaceTurn struct {
	configRevision seam.ConfigRevision
	workspaceRoot  string
	cmd            seam.SendCommand
	definition     *seam.StandingAgentDefinition
	fresh          bool
}

// automaticPalaceText is the one definition of the Palace context a turn
// sends: the dispatch appends it to the keyframe and the next-request estimate
// counts the same text. An estimate logs at debug so a meter refresh leaves no
// per-turn receipt.
func (a *Authority) automaticPalaceText(ctx context.Context, log *slog.Logger, turn palaceTurn, estimate bool) string {
	if a.palaceTurnContext == nil {
		return ""
	}
	// Only a database explicitly named on the elected agent is an identity-role
	// mapping here. A first-use generated database or global memory default does
	// not silently become six Palace roles.
	database := ""
	if turn.definition != nil && turn.definition.Database != nil {
		database = *turn.definition.Database
	}
	level := slog.LevelInfo
	if estimate {
		level = slog.LevelDebug
	}
	// Use the operation lifetime. Embedding already owns its configured timeout;
	// an unrelated short wrapper deadline made every real lookup expire before
	// it could finish. Stop cancels this same context, including those reads.
	bootstrap := turn.fresh
	if store, ok := a.store.(seam.ContextRolloverStore); ok && bootstrap {
		// Controlled handoff already captured its explicit orientation. Do not
		// append another session bootstrap to that same fresh conversation.
		retained, err := store.ReadContextBootstrap(ctx, turn.cmd.ConversationID)
		bootstrap = err == nil && retained == ""
	}
	started := time.Now()
	result, err := a.palaceTurnContext.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
		ConversationID: turn.cmd.ConversationID, StandingAgentID: turn.cmd.StandingAgentID,
		ConfigRevision: turn.configRevision, Database: database, WorkspaceRoot: turn.workspaceRoot,
		Bootstrap: bootstrap, Prompt: palaceHumanPrompt(turn.cmd),
	})
	if err != nil {
		log.Log(ctx, level, "message: automatic Palace context read incomplete", "decision_point", "palace_context", "database", database,
			"cause_type", "context_read_unavailable", "routing_status", result.RoutingStatus,
			"missing_role_count", result.MissingRoleCount, "elapsed_ms", time.Since(started).Milliseconds(), "estimate", estimate)
	}
	text := ""
	if result.Text != "" && utf8.ValidString(result.Text) && len(result.Text) <= 16<<10 {
		text = result.Text
	}
	log.Log(ctx, level, "message: automatic Palace context prepared", "decision_point", "palace_context", "database", database,
		"bootstrap_requested", bootstrap, "bootstrap_read", result.BootstrapRead, "whiff_count", result.WhiffCount,
		"omitted_count", result.OmittedCount, "missing_role_count", result.MissingRoleCount,
		"routing_status", result.RoutingStatus, "bytes", len(result.Text), "elapsed_ms", time.Since(started).Milliseconds(), "estimate", estimate)
	return text
}

func palaceHumanPrompt(cmd seam.SendCommand) string {
	var content seam.Content
	if len(cmd.InboxBatch) == 0 {
		content = cmd.Input
	} else {
		for _, item := range cmd.InboxBatch {
			if item.Origin == "operator" {
				content.Blocks = append(content.Blocks, item.Content.Blocks...)
			}
		}
	}
	var text strings.Builder
	for _, block := range content.Blocks {
		if block.Type != seam.ContentBlockText {
			continue
		}
		if text.Len()+len(block.Text)+1 > 8192 {
			break
		}
		text.WriteString(block.Text)
		text.WriteByte('\n')
	}
	return text.String()
}
