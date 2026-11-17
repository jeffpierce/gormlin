package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// continuationNativeSession finds the native session the next native turn
// continues: the head's own native_session line when it names a started
// provider turn, otherwise the newest earlier committed line that does. For
// an earlier line it also returns every head committed after that line's
// head, oldest first, with the route that committed it, so the continuation
// policy can tell whether that thread still holds the conversation. A line
// whose head was never committed (its commit stopped before the result line)
// or that names a later generation is never used.
func continuationNativeSession(ctx context.Context, files *TranscriptFiles, conversationID, headID string, generation int64) (nativeSessionFact, *seam.ContinuationThreadSource, bool, error) {
	heads, err := headHistory(ctx, files, seam.OpaqueID(conversationID))
	if err != nil {
		return nativeSessionFact{}, nil, false, err
	}
	committed := make(map[int64]string, len(heads))
	for _, head := range heads {
		committed[head.Generation] = head.HeadID
	}
	if committed[generation] != headID {
		return nativeSessionFact{}, nil, false, nil
	}
	facts, err := files.FactHistory(ctx, conversationID, factNativeSession)
	if err != nil {
		return nativeSessionFact{}, nil, false, err
	}
	turnless := map[int64]bool{}
	for i := len(facts) - 1; i >= 0; i-- {
		var fact nativeSessionFact
		if err := json.Unmarshal(facts[i], &fact); err != nil {
			return fact, nil, false, err
		}
		if fact.Generation > generation || committed[fact.Generation] != fact.HeadID {
			continue
		}
		if fact.Session.ProviderSessionID == "" || fact.Session.ProviderTurnID == "" {
			turnless[fact.Generation] = true
			continue
		}
		if fact.Generation == generation {
			return fact, nil, true, nil
		}
		later, err := turnsAfter(ctx, files, conversationID, heads, fact.Generation, generation, turnless)
		if err != nil {
			return nativeSessionFact{}, nil, false, err
		}
		slog.Default().Debug("conversation.native_session.earlier_line", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "head_id", headID, "generation", generation,
			"line_head_id", fact.HeadID, "line_generation", fact.Generation, "thread_id", fact.Session.ProviderSessionID,
			"later_heads", len(later))
		return fact, &seam.ContinuationThreadSource{HeadID: seam.OpaqueID(fact.HeadID), Generation: int(fact.Generation), Later: later}, true, nil
	}
	return nativeSessionFact{}, nil, false, nil
}

// turnsAfter lists the committed heads in (from, to], oldest first, each with
// the route its committed turn result names. A head with no committed turn
// result (a copied or handed-off entry) carries no route.
func turnsAfter(ctx context.Context, files *TranscriptFiles, conversationID string, heads []Head, from, to int64, turnless map[int64]bool) ([]seam.ContinuationLaterTurn, error) {
	results, committedOps, _, err := files.TerminalResults(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	byGeneration := map[int64]seam.Result{}
	for _, line := range results {
		var result seam.Result
		if !committedOps[line.OperationID] || json.Unmarshal(line.Result, &result) != nil {
			continue
		}
		if g := int64(result.ConversationGeneration); g > from && g <= to {
			byGeneration[g] = result
		}
	}
	var out []seam.ContinuationLaterTurn
	for _, head := range heads {
		if head.Generation <= from || head.Generation > to {
			continue
		}
		turn := seam.ContinuationLaterTurn{HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation), NativeLine: turnless[head.Generation]}
		if result, ok := byGeneration[head.Generation]; ok {
			turn.OperationID, turn.Outcome = result.OperationID, result.Outcome
			turn.Binding, turn.RouteModel = result.ActualBinding, seam.CloneRouteModelCoordinate(result.ActualRouteModel)
		}
		out = append(out, turn)
	}
	return out, nil
}
