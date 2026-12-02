package message

import (
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
		job.appendHarnessContext(req, " | Human requested /compact: write your session_summary (the record of what happened) and your handoff as the continuation brief that argument describes (headings "+contextbrief.HeadingNames()+"; only what the user wrote is a request or ruling, quoted verbatim with its time; full ids of work in flight), then call introspect action compact_controlled with your explicit Palace profile or role scope. Controlled compaction continues this same chat from your handoff after this turn ends; do not claim it completed before the host confirms it.")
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
