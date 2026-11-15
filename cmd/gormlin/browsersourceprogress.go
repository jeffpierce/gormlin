package main

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// observeSourceRead retains one qualified native page read for the accepted
// operation that issued it. Only a completed read reaches here, so the count is
// an observation of reads that actually returned content, never a plan.
//
// A page read acquires no input lease (reads do not
// acquire), so this observation never changes owner state and never opens the
// ownership banner by itself; it only qualifies the operation it belongs to.
// Without an accepted operation identity there is nothing to attribute the read
// to, so no progress is published at all rather than a count with no owner.
func (b *browserWiring) observeSourceRead(ctx context.Context, observedURL string) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" {
		b.log.Debug("browser source read unattributed", "module", string(seam.ModuleBrowser),
			"reason", "no_accepted_operation", "latest_host", sourceReadHost(observedURL))
		return
	}
	host := sourceReadHost(observedURL)
	b.mu.Lock()
	targetID, generation := b.targetID, b.generation
	previous := 0
	current := b.sourceProgress
	fresh := current == nil || current.OperationID != execution.OperationID ||
		current.TargetID != targetID || current.Generation != generation
	if !fresh {
		previous = current.SourcesRead
	}
	next := seam.BrowserSourceProgress{
		OperationID: execution.OperationID, StandingAgentID: execution.StandingAgentID,
		TargetID: targetID, Generation: generation, SourcesRead: previous + 1,
		LatestHost: host, ObservedAt: time.Now().UTC(),
	}
	b.sourceProgress = &next
	b.mu.Unlock()
	if fresh && execution.OperationDone != nil {
		b.startBrowserSettlement(func() { b.clearSourceProgressWhenDone(execution.OperationID, execution.OperationDone) })
	}
	b.log.Debug("browser source read observed", "module", string(seam.ModuleBrowser),
		"operation_id", execution.OperationID, "standing_agent_id", execution.StandingAgentID,
		"tool_call_id", execution.ToolCallID, "target_id", targetID, "generation", generation,
		"sources_read", next.SourcesRead, "restarted_count", fresh, "latest_host", host)
	b.postState()
}

// clearSourceProgressWhenDone withdraws an operation's count when the
// operation ends, so no later owner is shown it.
func (b *browserWiring) clearSourceProgressWhenDone(operationID seam.OpaqueID, done <-chan struct{}) {
	<-done
	b.mu.Lock()
	cleared := b.sourceProgress != nil && b.sourceProgress.OperationID == operationID
	if cleared {
		b.sourceProgress = nil
	}
	b.mu.Unlock()
	if !cleared {
		return
	}
	b.log.Debug("browser source progress cleared", "module", string(seam.ModuleBrowser),
		"operation_id", operationID, "reason", "operation_done")
	b.postState()
}

// sourceProgressLocked copies the retained progress for the current target. A
// count observed against a replaced target or generation is not presented as
// this target's progress; the caller holds b.mu.
func (b *browserWiring) sourceProgressLocked() *seam.BrowserSourceProgress {
	if b.sourceProgress == nil || b.sourceProgress.TargetID != b.targetID || b.sourceProgress.Generation != b.generation {
		return nil
	}
	copied := *b.sourceProgress
	return &copied
}

// sourceReadHost keeps the registrable host of the read source and discards
// every other part of the URL: user info, path, query and fragment can carry
// credentials or page-supplied content, and the operator surface needs only
// which host the latest source came from.
func sourceReadHost(observedURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(observedURL))
	if err != nil || parsed == nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if len(host) > 128 {
		return ""
	}
	return host
}
