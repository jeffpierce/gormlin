package palacecontext

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnWhiff is what one turn's whiff ran, for habituation and the receipt.
// session keys habituation; topic is the message's own topic and
// previousTopic the previous turn's, under which its hits are habituated (a
// short follow-up has no topic of its own: recording them under the empty
// topic held them back from every later topic-less follow-up).
type turnWhiff struct {
	session       string
	topic         map[string]struct{}
	previousTopic map[string]struct{}
	// skip names why no whiff ran, for the prepared line ("" when one ran).
	skip string
	// standIn: an estimate carries the last real turn's previous-turn whiffs.
	standIn bool
	// previousDegraded is why the previous-turn query degraded ("" if not).
	previousDegraded string
}

// runTurnWhiff decides the turn's whiff and fills data with its hits.
//
//   - The message's own query runs when the prompt has at least
//     minPromptBytes and is not a bare acknowledgement; the whiff's own
//     prompt gate decides everything else (greetings, commands).
//   - The previous turn's query runs beside it whenever the conversation has
//     a previous turn, so a follow-up too short or too vague to whiff on its
//     own ('Fix it.', 'Yes, do it.') finds its topic there; an
//     acknowledgement ('thanks', 'nice') closes the topic and gets neither
//     (w2fix R3 must not come back through the second query).
//   - The context meter's estimate (req.Estimate) runs no retrieval at all
//     and records nothing: it reuses the previous-turn whiffs the last real
//     turn of this conversation rendered as its size stand-in (w2ctx review
//     C1: an estimate's whiff habituated memories no model ever saw and
//     logged three WARNs per meter read with the embedder down).
func (s *Service) runTurnWhiff(ctx context.Context, req seam.PalaceTurnContextRequest, route palacescope.WorkspaceBootstrapRoute, data *contextEnvelope, failed *degradedStages) turnWhiff {
	turn := turnWhiff{session: "chat:" + string(req.ConversationID), topic: promptTopic(req.Prompt)}
	previous := req.Previous.QueryText()
	turn.previousTopic = promptTopic(previous)
	ack := palace.WhiffPromptAcknowledgement(req.Prompt)
	ownQuery := len(req.Prompt) >= minPromptBytes && !ack
	contextQuery := previous != "" && !ack
	switch {
	case req.Estimate:
		turn.skip = "estimate_reads_no_whiff"
		if s.whiff != nil {
			data.WhiffStatus = "skipped_short_prompt"
		}
		if hits := s.lastPrevious.get(turn.session); len(hits) > 0 {
			data.PreviousTurnWhiffs, turn.standIn = hits, true
		}
		return turn
	case !ownQuery && !contextQuery:
		status := "skipped_short_prompt"
		turn.skip = "short_prompt"
		if ack {
			// 'ok' and 'thanks' are labelled like 'nice', not as too short.
			turn.skip, status = string(palace.WhiffReasonPromptAcknowledgement), "skipped_acknowledgement"
		}
		if s.whiff != nil {
			data.WhiffStatus = status
		}
		return turn
	case req.Database == "":
		// No personal scope was resolved, so no whiff was attempted. An
		// invalid workspace route is already recorded as a bootstrap failure.
		data.WhiffStatus = "skipped_no_scope"
		return turn
	case s.whiff == nil:
		failed.whiff = true
		data.WhiffStatus, data.WhiffCause = "unavailable", "service_unavailable"
		return turn
	case ctx.Err() != nil:
		failed.whiff = true
		data.WhiffStatus, data.WhiffCause = "unavailable", readCause(ctx, ctx.Err())
		return turn
	}
	started := time.Now()
	whiffReq := whiffRequestFor(route.ResolvedScope, req.Database, route.Request.Profile)
	whiffReq.ConversationID = req.ConversationID
	if ownQuery {
		whiffReq.Prompt = req.Prompt
	}
	if contextQuery {
		whiffReq.ContextQuery = previous
		whiffReq.ContextBytes, whiffReq.ContextSource = len(previous), req.Previous.Source
	}
	whiffReq.Skip = func(database string, id int64) bool {
		return s.habituation.recent(turn.session, turn.topic, database, id, defaultHabituation, started)
	}
	whiffReq.ContextSkip = func(database string, id int64) bool {
		return s.habituation.recent(turn.session, turn.previousTopic, database, id, defaultHabituation, started)
	}
	payload, err := s.whiff.Whiff(ctx, whiffReq)
	data.WhiffMS = time.Since(started).Milliseconds()
	if err != nil {
		failed.whiff = true
		data.WhiffStatus = "unavailable"
		if errors.Is(err, ErrWhiffDegraded) {
			data.WhiffStatus = "degraded"
		}
		data.WhiffCause = readCause(ctx, err)
	} else {
		data.WhiffStatus = "available"
	}
	if payload.PreviousTurnDegradedCause != "" {
		// The previous-turn query failed alone (embedder down after a control
		// word, '1'): the model is told, but the turn is not failed, so no
		// WARN is added (whiff_context_outage.go). An own failure keeps its
		// own status and cause.
		turn.previousDegraded = readCause(ctx, WhiffDegraded(payload.PreviousTurnDegradedCause))
		if err == nil {
			data.WhiffStatus, data.WhiffCause = "degraded", "previous_turn_"+turn.previousDegraded
		}
	}
	data.WhiffsTruncated = payload.Truncated
	data.OmittedCount += max(0, payload.TruncatedCount)
	data.Whiffs = cloneHits(payload.Hits)
	data.PreviousTurnWhiffs = cloneHits(payload.PreviousTurnHits)
	return turn
}

// recordShown habituates what a real turn rendered, each list under the
// topic of the query that found it, and keeps the rendered previous-turn
// whiffs as the meter estimate's size stand-in. An estimate records nothing.
// attrs are the prepared line's keys for what the whiff ran: whiff_skip says
// why none ran ("" when one did), previous_turn_whiff_count how many of
// whiff_count came from the previous turn, previous_turn_standin that an
// estimate counted the last real turn's instead of retrieving,
// previous_turn_degraded_cause why the previous-turn query degraded.
func (t turnWhiff) attrs(out seam.PalaceTurnContext) []any {
	return []any{"whiff_skip", t.skip, "previous_turn_whiff_count", out.PreviousTurnWhiffCount, "previous_turn_standin", t.standIn,
		"previous_turn_degraded_cause", t.previousDegraded}
}

// sent is whether the context reached the model at all.
func (s *Service) recordShown(req seam.PalaceTurnContextRequest, turn turnWhiff, rendered contextEnvelope, sent bool) {
	if req.Estimate {
		return
	}
	now := time.Now()
	if !sent {
		rendered = contextEnvelope{}
	}
	s.habituation.record(turn.session, turn.topic, rendered.Whiffs, defaultHabituation, now)
	s.habituation.record(turn.session, turn.previousTopic, rendered.PreviousTurnWhiffs, defaultHabituation, now)
	s.lastPrevious.put(turn.session, rendered.PreviousTurnWhiffs, now)
}
