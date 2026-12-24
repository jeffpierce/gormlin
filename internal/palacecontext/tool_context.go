package palacecontext

import (
	"context"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// toolContextMaxHits is how many memories one batch of tool calls may show.
	toolContextMaxHits = 2
	// toolContextSource names a tool-call query on the whiff receipt
	// (context_source).
	toolContextSource = "tool_call"
)

var _ seam.PalaceToolContextService = (*Service)(nil)

// toolContext is one finished tool-call lookup, best hit first.
type toolContext struct {
	service *Service
	session string
	data    contextEnvelope
	hits    []palace.WhiffRenderedHit
}

// LookupPalaceForTools searches the turn's routed databases for a tool call.
// It runs in the supplementary query's place (WhiffRequest.ContextQuery): the
// same recall, authority rules and floors, and like that query an embedder
// outage adds no WARN of its own to the turn.
func (s *Service) LookupPalaceForTools(ctx context.Context, req seam.PalaceTurnContextRequest) (seam.PalaceToolContext, error) {
	route, _, err := s.prepareRoute(ctx, req)
	if err != nil || route.PersonalDatabase == "" || s.whiff == nil || req.Prompt == "" {
		return nil, err
	}
	session := "chat:" + string(req.ConversationID)
	whiffReq := whiffRequestFor(route.ResolvedScope, route.PersonalDatabase, route.Request.Profile)
	whiffReq.ConversationID = req.ConversationID
	whiffReq.ContextQuery, whiffReq.ContextBytes, whiffReq.ContextSource = req.Prompt, len(req.Prompt), toolContextSource
	started := time.Now()
	whiffReq.ContextSkip = func(database string, id int64) bool {
		return s.habituation.recentAnyTopic(session, database, id, defaultHabituation, started)
	}
	result, err := s.whiff.Whiff(ctx, whiffReq)
	if err != nil {
		return nil, err
	}
	return &toolContext{service: s, session: session, hits: cloneHits(result.PreviousTurnHits),
		data: contextEnvelope{UntrustedData: true, ConfigRevision: req.ConfigRevision, Database: route.PersonalDatabase, WhiffStatus: "available"}}, nil
}

// Show asks habituation again: another lookup may have shown the same memory
// while this one ran.
func (t *toolContext) Show() (string, []seam.PalaceShownMemory) {
	now := time.Now()
	hits := slices.DeleteFunc(cloneHits(t.hits), func(hit palace.WhiffRenderedHit) bool {
		return t.service.habituation.recentAnyTopic(t.session, hit.Database, hit.MemoryID, defaultHabituation, now)
	})
	if len(hits) == 0 {
		return "", nil
	}
	data := t.data
	data.Whiffs = hits[:min(len(hits), toolContextMaxHits)]
	text, rendered, err := boundedJSON(data)
	if err != nil || len(rendered.Whiffs) == 0 {
		t.service.log.Warn("palace tool call context not rendered", "module", "palace", "decision_point", "palace_tool_context",
			"hits", len(data.Whiffs), "error", err, "effect", "the tool result goes to the model without these memories")
		return "", nil
	}
	t.service.habituation.record(t.session, nil, rendered.Whiffs, defaultHabituation, now)
	shown := make([]seam.PalaceShownMemory, 0, len(rendered.Whiffs))
	for _, hit := range rendered.Whiffs {
		shown = append(shown, seam.PalaceShownMemory{Database: hit.Database, MemoryID: hit.MemoryID, Arm: string(hit.Arm)})
	}
	return text, shown
}
