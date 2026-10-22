package managedbroker

import "github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"

// Record routing evidence before failure starts shutdown. Never include params,
// bodies, or unbounded/invalid identifiers in the required receipt.
func (b *broker) recordUnownedEventLocked(event managedprocess.Event, ids eventIdentity) {
	method, thread, turn := event.Method, ids.ThreadID, ids.TurnID
	methodQualified := identifier(method)
	threadQualified, turnQualified := identifier(thread), identifier(turn)
	if !methodQualified {
		method = "[unqualified]"
	}
	if !threadQualified {
		thread = ""
	}
	if !turnQualified {
		turn = ""
	}
	b.record(nil, "semantic_event_rejected", "semantic_event_owner_missing",
		"method", method, "method_qualified", methodQualified, "request", event.Request,
		"thread_id", thread, "thread_id_qualified", threadQualified,
		"turn_id", turn, "turn_id_qualified", turnQualified)
}
