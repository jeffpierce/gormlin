package managedbroker

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

type eventIdentity struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	Thread   struct {
		ID string `json:"id"`
	} `json:"thread"`
	Turn struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"turn"`
}

func (b *broker) readEvents() {
	defer close(b.eventsDone)
	for {
		select {
		case <-b.process.Done():
			b.drainProcessEvents()
			b.owner.mu.Lock()
			if !b.closing {
				err := b.process.Failure()
				if err == nil {
					err = failure("process_connection_closed")
				}
				b.failLocked(err)
			}
			b.owner.mu.Unlock()
			return
		case event, ok := <-b.process.Notifications():
			if !ok {
				b.owner.mu.Lock()
				b.failLocked(failure("process_events_closed"))
				b.owner.mu.Unlock()
				return
			}
			b.owner.mu.Lock()
			b.routeLocked(event, false)
			b.owner.mu.Unlock()
			event.Release()
		}
	}
}

func (b *broker) routeLocked(event managedprocess.Event, replay bool) {
	if len(event.Params) > appserver.MaxFrameBytes {
		b.failLocked(failure("event_size_exceeded"))
		return
	}
	var ids eventIdentity
	if json.Unmarshal(event.Params, &ids) != nil {
		b.failLocked(failure("event_shape_invalid"))
		return
	}
	if ids.ThreadID == "" {
		ids.ThreadID = ids.Thread.ID
	}
	if ids.TurnID == "" {
		ids.TurnID = ids.Turn.ID
	}
	if b.routeLateUsageLocked(event, ids) {
		return
	}
	if b.closing {
		b.rejectLocked(event, "broker_closing")
		return
	}
	if processObservation(event.Method) && !event.Request {
		if event.Method == "mcpServer/startupStatus/updated" {
			if details := mcpStartupDetails(event.Params); details != nil {
				threadID := ""
				if identifier(ids.ThreadID) {
					threadID = ids.ThreadID
				}
				b.record(nil, "process_observation", "mcp_server_startup_status", append(details,
					"thread_id", threadID)...)
			} else {
				b.record(nil, "process_observation", "mcp_server_startup_status_unqualified",
					"server", "other_or_unqualified")
			}
		} else {
			state := "process_observation"
			warn, details := processObservationDetail(event.Method, event.Params)
			if warn {
				state = "process_warning"
			}
			b.record(nil, state, event.Method, append([]any{"method", event.Method, "request", false}, details...)...)
			b.deliverThreadWarningLocked(event, ids)
		}
		return
	}
	if event.Method == appserver.NotifThreadStarted {
		if b.pendingThread != nil && b.threads[ids.ThreadID] == nil {
			if b.pendingThread.bindThreadLocked(ids.ThreadID) != nil {
				b.failLocked(failure("thread_started_identity_mismatch"))
				return
			}
			b.flushEarlyLocked()
		} else if b.threads[ids.ThreadID] == nil {
			b.failLocked(failure("thread_started_owner_missing"))
			return
		}
	}
	if ids.ThreadID == "" {
		b.recordUnownedEventLocked(event, ids)
		b.rejectLocked(event, "event_owner_missing")
		b.failLocked(failure("semantic_event_owner_missing"))
		return
	}
	owner := b.threads[ids.ThreadID]
	if owner == nil {
		if b.tombstones[turnKey{ids.ThreadID, ids.TurnID}] {
			b.rejectLocked(event, "released_turn")
			b.record(nil, "late_event_tombstone", event.Method)
			return
		}
		if b.pendingThread != nil && !replay {
			if len(b.early) >= 128 {
				b.failLocked(failure("provisional_buffer_exceeded"))
				return
			}
			copyEvent, ok := event.Clone()
			if !ok {
				b.failLocked(failure("event_lease_released"))
				return
			}
			b.early = append(b.early, copyEvent)
			return
		}
		if b.copyObserversLocked(event, ids) {
			return
		}
		b.recordUnownedEventLocked(event, ids)
		b.rejectLocked(event, "event_owner_missing")
		b.failLocked(failure("semantic_event_owner_missing"))
		return
	}
	if owner.spec.Kind == "context-compaction" && owner.compactionIssued && ids.TurnID != "" && ids.TurnID != owner.turn &&
		(event.Method == appserver.NotifTurnStarted || contextCompactionItem(event)) {
		if owner.turn != "" && len(b.tombstones) < maxTombstones {
			b.tombstones[turnKey{owner.thread, owner.turn}] = true
		}
		owner.turn, owner.turnIssued = ids.TurnID, true
		owner.snapshotLocked()
		b.record(owner, "context_compaction_turn_bound", "none")
	}
	if ids.TurnID != "" {
		if b.tombstones[turnKey{ids.ThreadID, ids.TurnID}] && (owner.turn != ids.TurnID || (owner.released && event.Method != appserver.NotifTurnCompleted)) {
			b.rejectLocked(event, "released_turn")
			b.record(owner, "late_event_tombstone", event.Method)
			return
		}
		if owner.turn == "" && b.pendingTurns[ids.ThreadID] == owner {
			if owner.bindTurnLocked(ids.TurnID) != nil {
				b.failLocked(failure("turn_event_identity_mismatch"))
				return
			}
		}
		if owner.turn != ids.TurnID {
			// Exact old-turn events observed during history loading are not the new
			// operation's usage. Preserve the old identity as an explicit tombstone.
			if !owner.turnIssued && !event.Request {
				if len(b.tombstones) >= maxTombstones {
					owner.failLocked(failure("tombstone_limit"))
					return
				}
				b.tombstones[turnKey{ids.ThreadID, ids.TurnID}] = true
				b.record(owner, "historical_event_observed", event.Method)
				b.copyObserversLocked(event, ids)
				return
			}
			b.rejectLocked(event, "turn_identity_mismatch")
			b.failLocked(failure("semantic_turn_identity_mismatch"))
			return
		}
	} else if event.Request || event.Method == appserver.NotifTokenUsage || event.Method == appserver.NotifError || strings.HasPrefix(event.Method, "turn/") || strings.HasPrefix(event.Method, "item/") {
		b.rejectLocked(event, "turn_identity_missing")
		b.failLocked(failure("semantic_turn_identity_missing"))
		return
	}
	if event.Method == appserver.NotifTurnCompleted && terminalStatus(ids.Turn.Status) {
		owner.terminalStatus = ids.Turn.Status
		if !owner.terminalSeen {
			owner.terminalSeen = true
			close(owner.terminal)
		}
		owner.preserveUsageLocked()
		if !owner.ambiguous {
			delete(b.fences, owner.thread)
			delete(b.pendingTurns, owner.thread)
			if owner.released {
				delete(b.threads, owner.thread)
				delete(b.participants, owner)
			}
		}
		b.record(owner, "terminal_observed", ids.Turn.Status)
		b.owner.signalLocked()
	}
	if (owner.spec.Kind == "dispatch" || owner.spec.Kind == "context-compaction") && !owner.released {
		copyEvent, ok := event.Clone()
		if !ok {
			b.failLocked(failure("event_lease_released"))
			return
		}
		b.deliverLocked(owner, copyEvent)
	} else {
		b.rejectLocked(event, "no_dispatch_owner")
	}
	b.copyObserversLocked(event, ids)
}

func contextCompactionItem(event managedprocess.Event) bool {
	if event.Method != appserver.NotifItemStarted && event.Method != appserver.NotifItemCompleted {
		return false
	}
	var p struct {
		Item json.RawMessage `json:"item"`
	}
	if json.Unmarshal(event.Params, &p) != nil {
		return false
	}
	var item struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	return json.Unmarshal(p.Item, &item) == nil && item.ID != "" && item.Type == appserver.ItemTypeContextCompaction
}

func (b *broker) drainProcessEvents() {
	for {
		select {
		case event, ok := <-b.process.Notifications():
			if !ok {
				return
			}
			b.owner.mu.Lock()
			b.routeLocked(event, false)
			b.owner.mu.Unlock()
			event.Release()
		default:
			return
		}
	}
}

func (b *broker) flushEarlyLocked() {
	early := b.early
	b.early = nil
	for _, event := range early {
		b.routeLocked(event, true)
		event.Release()
	}
}

func (b *broker) discardEarlyLocked() {
	for _, event := range b.early {
		event.Release()
	}
	b.early = nil
}

func (b *broker) deliverLocked(p *Participant, event managedprocess.Event) {
	if p.failure != nil || p.closing {
		b.rejectLocked(event, "participant_unavailable")
		event.Release()
		return
	}
	if event.Reply != nil {
		wrapped, ok := b.reserveCallbackLocked(p, event.Reply)
		if !ok {
			b.rejectLocked(event, "callback_quota_exceeded")
			event.Release()
			b.record(p, "callback_refused", "quota")
			return
		}
		event.Reply = wrapped
	}
	select {
	case p.events <- event:
	default:
		b.rejectLocked(event, "participant_queue_overflow")
		event.Release()
		p.failLocked(failure("participant_queue_overflow"))
		b.fences[p.thread] = true
	}
}
