package managedbroker

import "github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"

// passUnownedEventLocked handles an event about a thread no turn here owns:
// Codex opens threads of its own (a helper, its compaction), and its process
// reports on them on the same connection. Such an event belongs to no turn of
// this host, so it is not delivered and it ends nothing: the running turns and
// the connection carry on. A request among them is answered as not handled so
// Codex does not wait on it. The first event of each such thread is recorded;
// later ones are counted on the broker.
func (b *broker) passUnownedEventLocked(event managedprocess.Event, ids eventIdentity) {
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
	if b.unowned == nil {
		b.unowned = map[string]int{}
	}
	b.unowned[thread]++
	if b.unowned[thread] == 1 {
		b.record(nil, "unowned_thread_event", "thread_not_started_by_this_host",
			"method", method, "method_qualified", methodQualified, "request", event.Request,
			"thread_id", thread, "thread_id_qualified", threadQualified,
			"turn_id", turn, "turn_id_qualified", turnQualified, "active_participants", len(b.participants),
			"effect", "not delivered to any turn; running turns and the connection continue")
	}
	if event.Request {
		b.rejectLocked(event, "event_owner_missing")
	}
}
