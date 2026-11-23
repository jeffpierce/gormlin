package bridge

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Lane keys name the one target whose writes must stay ordered. Requests under
// different keys never wait for each other; a request with no key runs at once.
func ConversationKey(id seam.OpaqueID) string { return keyOf("conversation", string(id)) }
func GoalKey(id seam.OpaqueID) string         { return keyOf("goal", string(id)) }
func RunKey(id seam.OpaqueID) string          { return keyOf("run", string(id)) }

func keyOf(kind, id string) string {
	if id == "" {
		return ""
	}
	return kind + ":" + id
}

// keyLabel is the key as the log names it.
func keyLabel(key string) string {
	if key == "" {
		return "immediate"
	}
	return key
}

// defaultLaneKey is the key of a request whose route named none. Only the
// command lane carries writes the page expects in order. A command that names
// a conversation keeps its order with that conversation's other writes (a
// model choice after a model choice, both after the send before them); any
// other command keeps its order per route (one config write after another).
// Two different keys never wait for each other. The control and diagnostic
// lanes carry stops, cancels, answers and reads: no key, run at once.
func defaultLaneKey(which seam.AdmissionLane, env Envelope) string {
	if which != seam.LaneCommand {
		return ""
	}
	if key := ConversationKey(peekLaneKey(env).ConversationID); key != "" {
		return key
	}
	return routeKey(env.SchemaVersion)
}

func routeKey(schema string) string { return "route:" + schema }

func (l *Lanes) defaultKeyFor(which seam.AdmissionLane, corr string) string {
	if which != seam.LaneCommand {
		return ""
	}
	l.mu.Lock()
	schema := l.marks[corr].schema
	l.mu.Unlock()
	return routeKey(schema)
}

// SubmitKeyedRequest admits a write that must stay ordered with the other
// writes for the same key. An empty key runs at once.
func (l *Lanes) SubmitKeyedRequest(which seam.AdmissionLane, key string, env Envelope, job func(context.Context)) (bool, *seam.Rejection) {
	env = l.captureRequest(env)
	a := env.admission
	return l.dispatch(which, key, env.CorrelationID, env.guardJob(job), a.closeSafe, a.ctx)
}

// waitingLocked is how many jobs are queued (not running) under key.
func (l *Lanes) waitingLocked(key string) int {
	if q := l.keys[key]; q != nil {
		return len(q.waiting)
	}
	return 0
}

func (l *Lanes) waitingByLaneLocked() map[string]int {
	out := make(map[string]int, 3)
	for _, q := range l.keys {
		for _, j := range q.waiting {
			out[string(j.lane)]++
		}
	}
	return out
}

// laneKeyHead is the identity every routed payload may carry; peekLaneKey reads
// it without a full decode so a route can key its write.
type laneKeyHead struct {
	ConversationID seam.OpaqueID `json:"conversation_id"`
	GoalID         seam.OpaqueID `json:"goal_id"`
	RunID          seam.OpaqueID `json:"run_id"`
}

func peekLaneKey(env Envelope) laneKeyHead {
	var head laneKeyHead
	_ = json.Unmarshal(env.Payload, &head) // a malformed payload has no key; its route refuses it
	return head
}
