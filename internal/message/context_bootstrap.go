package message

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) withContextBootstrap(ctx context.Context, req seam.DispatchRequest) (seam.DispatchRequest, error) {
	if a.finishContextRollover == nil || req.Purpose != "" {
		return req, nil
	}
	// The handoff rides the successor's first request only; after that its turn
	// is in the transcript like any other message.
	if len(req.History.Entries) > 0 {
		return req, nil
	}
	store, ok := a.store.(seam.ContextRolloverStore)
	if !ok {
		return req, nil
	}
	bootstrap, err := store.ReadContextBootstrap(ctx, req.Command.ConversationID)
	if err != nil {
		return req, fmt.Errorf("read fresh-conversation bootstrap: %w", err)
	}
	if bootstrap == "" {
		return req, nil
	}
	recovery := seam.HarnessRecovery{}
	if req.History.Recovery != nil {
		recovery = *req.History.Recovery
	}
	a.log.Info("message: fresh-conversation handoff included", "module", "message", "receipt", true,
		"conversation_id", req.Command.ConversationID, "decision", "include_handoff", "cause", "first_request_of_successor",
		"handoff_bytes", len(bootstrap), "included", true)
	recovery.Text = strings.TrimSpace(bootstrap + "\n\n" + recovery.Text)
	req.History.Recovery = &recovery
	return req, nil
}

func compactionSlashMethod(content seam.Content) string {
	var text strings.Builder
	for _, block := range content.Blocks {
		if block.Type != seam.ContentBlockText {
			return ""
		}
		text.WriteString(block.Text)
	}
	return catalog.HostSlashMethod(strings.TrimSpace(text.String()))
}

func (a *Authority) applyCompactionIntent(job *dispatchJob, req *seam.DispatchRequest) {
	if req.Purpose != "" {
		return
	}
	method := ""
	if job.cmd.Origin != nil && job.cmd.Origin.Kind == "local-gui" {
		if len(job.cmd.InboxBatch) == 0 {
			method = compactionSlashMethod(job.cmd.Input)
		}
		for _, item := range job.cmd.InboxBatch {
			if item.Origin == "operator" {
				if selected := compactionSlashMethod(item.Content); selected != "" {
					method = selected
				}
			}
		}
	}
	if method == "summarize" {
		a.mu.Lock()
		job.op.forceContextSummary = true
		a.mu.Unlock()
		job.appendHarnessContext(req, " | Human requested /compact summarize. Use the host's actual preparation outcome; do not infer completion from this request. Retain any accompanying task input.")
	} else if method == "controlled" {
		a.mu.Lock()
		job.op.contextCompactionTrigger = "slash"
		a.mu.Unlock()
		job.appendHarnessContext(req, " | Human requested /compact: prepare your session summary and complete continuation handoff, then call introspect action compact_controlled with your explicit Palace profile or role scope. Preserve the user's goals, constraints, pending work and exact child identifiers. Controlled compaction opens a fresh conversation; do not claim it completed before the host confirms it.")
	}
}

func (a *Authority) observeCompactionInboxIntent(job *dispatchJob, items []seam.InboxItem) {
	for _, item := range items {
		if item.Origin != "operator" {
			continue
		}
		method := compactionSlashMethod(item.Content)
		a.mu.Lock()
		if method == "summarize" {
			job.op.forceContextSummary = true
		}
		if method == "controlled" {
			job.op.contextCompactionTrigger = "slash"
		}
		a.mu.Unlock()
	}
}
