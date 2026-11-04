package message

import (
	"context"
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
	if a.palaceTurnContext == nil || req.Purpose != "" {
		return
	}
	// Only a database explicitly named on the elected agent is an identity-role
	// mapping here. A first-use generated database or global memory default does
	// not silently become six Palace roles.
	database := ""
	if job.agentDefinition != nil && job.agentDefinition.Database != nil {
		database = *job.agentDefinition.Database
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	// Use the operation lifetime. Embedding already owns its configured timeout;
	// an unrelated short wrapper deadline made every real lookup expire before
	// it could finish. Stop cancels this same context, including those reads.
	bootstrap := len(req.History.Entries) == 0
	if store, ok := a.store.(seam.ContextRolloverStore); ok && bootstrap {
		// Controlled handoff already captured its explicit orientation. Do not
		// append another session bootstrap to that same fresh conversation.
		retained, err := store.ReadContextBootstrap(ctx, job.cmd.ConversationID)
		bootstrap = err == nil && retained == ""
	}
	started := time.Now()
	result, err := a.palaceTurnContext.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
		ConversationID: job.cmd.ConversationID, StandingAgentID: job.cmd.StandingAgentID,
		ConfigRevision: job.op.configRevision, Database: database, WorkspaceRoot: job.op.workspaceRoot,
		Bootstrap: bootstrap, Prompt: palaceHumanPrompt(job.cmd),
	})
	if err != nil {
		log.Info("message: automatic Palace context read incomplete", "decision_point", "palace_context", "database", database,
			"cause_type", "context_read_unavailable", "routing_status", result.RoutingStatus,
			"missing_role_count", result.MissingRoleCount, "elapsed_ms", time.Since(started).Milliseconds())
	}
	if result.Text != "" && utf8.ValidString(result.Text) && len(result.Text) <= 16<<10 {
		job.appendHarnessContext(req, "\n\n"+result.Text)
	}
	log.Info("message: automatic Palace context prepared", "decision_point", "palace_context", "database", database,
		"bootstrap_requested", bootstrap, "bootstrap_read", result.BootstrapRead, "whiff_count", result.WhiffCount,
		"omitted_count", result.OmittedCount, "missing_role_count", result.MissingRoleCount,
		"routing_status", result.RoutingStatus, "bytes", len(result.Text), "elapsed_ms", time.Since(started).Milliseconds())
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
