package heartbeat

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fireCandidate is one trigger schedule a notice named, snapshotted under the
// store mutex so busy can be asked without it.
type fireCandidate struct {
	id          seam.OpaqueID
	revision    int64
	destination seam.ConversationCoordinate
	entry       seam.HeartbeatFireEntry // Outcome "" while it still waits for busy or the apply
	askBusy     bool
	busy        bool
	busyCause   string
}

// fireRuleLocked is what a notice does to one matching schedule before busy
// is known: dropped_paused, coalesced, dropped_busy (its own wake is open; a
// run that could not be queued yet does not count, since a watch has no other
// due time that would end it),
// or "" with needBusy=true when while_busy=drop still has to ask the
// conversation, or "" with needBusy=false when it fires.
func (s *Store) fireRuleLocked(item *seam.HeartbeatSchedule) (outcome seam.HeartbeatFireOutcome, cause string, needBusy bool) {
	switch {
	case !item.Enabled:
		return seam.HeartbeatFireDroppedPause, string(item.PausedBy), false
	case !item.NextDueAt.IsZero():
		// Already due (or deferred to its gap): ten notices before the
		// scheduler looks are one firing.
		return seam.HeartbeatFireCoalesced, "already_due", false
	case item.Trigger.WhileBusy == seam.HeartbeatWhileBusyHold:
		return "", "", false
	case s.occurrenceOpen(string(item.PrincipalID), string(item.ScheduleID)) && !s.runUnqueuedLocked(item):
		return seam.HeartbeatFireDroppedBusy, "wake_open", false
	}
	return "", "", true
}

// runUnqueuedLocked reports whether the schedule's last run is claimed and a
// try to queue it failed. A run claimed a moment ago has no failed try and
// still counts as open.
func (s *Store) runUnqueuedLocked(item *seam.HeartbeatSchedule) bool {
	o := s.occurrences[string(item.LastOccurrenceID)]
	return o != nil && o.State == seam.HeartbeatOccurrencePending && o.Resolution == "" && o.HoldReason != ""
}

// triggerNoticeMatches reports whether a notice of kind names t: the kind must
// agree and the uri must be equal; an mcp_resource notice also names the server
// and a browser_tab notice names the watched element's selector (two watches
// on one page URL do not fire each other).
func triggerNoticeMatches(t *seam.HeartbeatTrigger, kind seam.HeartbeatTriggerKind, update seam.MCPResourceUpdate) bool {
	if t == nil || t.Kind != kind || t.URI != update.URI {
		return false
	}
	if kind == seam.HeartbeatTriggerBrowserTab {
		return t.Selector == update.Selector
	}
	return t.Server == update.Server
}

// Fire applies one notice (an MCP resource update or a browser tab change) to every
// schedule of the principal whose trigger names it. It only ever sets
// NextDueAt (and LastFiredAt); the scheduler, raised by the save, claims.
//
// busy reads the conversation authority, so it is called with the store
// mutex released: matches are snapshotted, busy is asked, and the apply
// re-locks and takes only schedules whose revision did not change in
// between. A schedule edited (or paused, or deleted) meanwhile is reported
// coalesced with cause schedule_changed and not fired: the busy answer was
// for the schedule before the edit, and re-asking could loop unbounded.
// Same-revision schedules are re-checked against the rules above, since a
// concurrent notice or claim does not change the revision. A nil busy is
// read as "not busy".
func (s *Store) Fire(ctx context.Context, principal seam.OpaqueID, update seam.MCPResourceUpdate, busy func(seam.ConversationCoordinate) (bool, string)) (out seam.HeartbeatFireResult, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) {
		return out, errors.New("heartbeat: fire identity is invalid")
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	s.mu.Lock()
	if err = s.loadLocked(); err != nil {
		s.mu.Unlock()
		return out, err
	}
	noticeKind := update.Kind
	if noticeKind == "" {
		noticeKind = seam.HeartbeatTriggerMCPResource
	}
	var cands []fireCandidate
	for _, item := range s.schedules {
		if item.PrincipalID != principal || !triggerNoticeMatches(item.Trigger, noticeKind, update) {
			continue
		}
		c := fireCandidate{id: item.ScheduleID, revision: item.Revision, destination: item.Destination}
		c.entry.ScheduleID = item.ScheduleID
		c.entry.Outcome, c.entry.Cause, c.askBusy = s.fireRuleLocked(item)
		if c.entry.Outcome == seam.HeartbeatFireCoalesced {
			c.entry.NextDueAt = item.NextDueAt // the due time this notice folded into
		}
		cands = append(cands, c)
	}
	s.mu.Unlock()
	sort.Slice(cands, func(i, j int) bool { return cands[i].id < cands[j].id })
	out.Matched = len(cands)
	if len(cands) == 0 {
		s.log.Info("heartbeat.trigger_unmatched", append(append([]any{"receipt", true, "server", update.Server}, uriFields(update.URI)...),
			"generation", update.Generation, "observed_at", update.ObservedAt)...)
		return out, nil
	}
	for i := range cands {
		if c := &cands[i]; c.askBusy && busy != nil {
			if c.busy, c.busyCause = busy(c.destination); c.busy && c.busyCause == "" {
				c.busyCause = "conversation_busy"
			}
		}
	}
	s.mu.Lock()
	previous := map[string]seam.HeartbeatSchedule{}
	now := time.Now().UTC()
	for i := range cands {
		if cands[i].entry.Outcome == "" {
			s.applyFireLocked(principal, &cands[i], now, previous)
		}
	}
	if len(previous) > 0 {
		if err = s.persistLocked(); err != nil {
			for id, old := range previous {
				*s.schedules[id] = old
			}
			s.mu.Unlock()
			s.log.Warn("heartbeat.trigger_fire_failed", append(append([]any{"server", update.Server}, uriFields(update.URI)...),
				"generation", update.Generation, "matched", out.Matched, "cause", err.Error(), "effect", "no schedule was made due by this notice")...)
			return out, err
		}
	}
	s.mu.Unlock()
	for _, c := range cands {
		out.Entries = append(out.Entries, c.entry)
		s.log.Info("heartbeat.trigger_fired", append(append([]any{"receipt", true, "schedule_id", c.id, "server", update.Server}, uriFields(update.URI)...),
			"generation", update.Generation, "observed_at", update.ObservedAt, "outcome", string(c.entry.Outcome), "next_due_at", c.entry.NextDueAt, "cause", c.entry.Cause)...)
	}
	return out, nil
}

// applyFireLocked settles one candidate that was still open after busy was
// asked, recording the schedule's prior state in previous when it changes it.
func (s *Store) applyFireLocked(principal seam.OpaqueID, c *fireCandidate, now time.Time, previous map[string]seam.HeartbeatSchedule) {
	item := s.schedules[string(c.id)]
	if item == nil || item.PrincipalID != principal || item.Revision != c.revision || item.Trigger == nil {
		c.entry.Outcome, c.entry.Cause = seam.HeartbeatFireCoalesced, "schedule_changed"
		return
	}
	var needBusy bool
	if c.entry.Outcome, c.entry.Cause, needBusy = s.fireRuleLocked(item); c.entry.Outcome != "" {
		if c.entry.Outcome == seam.HeartbeatFireCoalesced {
			c.entry.NextDueAt = item.NextDueAt
		}
		return
	}
	if needBusy && c.busy {
		c.entry.Outcome, c.entry.Cause = seam.HeartbeatFireDroppedBusy, c.busyCause
		return
	}
	due, outcome := now, seam.HeartbeatFireFired
	if !item.LastClaimedAt.IsZero() {
		if floor := item.LastClaimedAt.Add(time.Duration(item.Trigger.MinGapSeconds) * time.Second); floor.After(now) {
			due, outcome = floor.UTC(), seam.HeartbeatFireDeferredGap
		}
	}
	previous[string(item.ScheduleID)] = *item
	item.NextDueAt, item.LastFiredAt = due, now
	c.entry.Outcome, c.entry.NextDueAt = outcome, due
}

// TriggerWants is the sorted, deduplicated set of (server, uri) pairs the
// principal's ENABLED mcp_resource trigger schedules name. The MCP client
// subscribes to exactly this set. browser_tab triggers are not in it
// (TriggerTabWants names those).
func (s *Store) TriggerWants(_ context.Context, principal seam.OpaqueID) ([]seam.MCPResourceWant, error) {
	if err := s.valid(); err != nil {
		return nil, err
	}
	if !validID(principal) {
		return nil, errors.New("heartbeat: trigger wants identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	seen := map[seam.MCPResourceWant]bool{}
	out := []seam.MCPResourceWant{}
	for _, item := range s.schedules {
		if item.PrincipalID != principal || !item.Enabled || item.Trigger == nil || item.Trigger.Kind != seam.HeartbeatTriggerMCPResource {
			continue
		}
		want := seam.MCPResourceWant{Server: item.Trigger.Server, URI: item.Trigger.URI}
		if !seen[want] {
			seen[want] = true
			out = append(out, want)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].URI < out[j].URI
	})
	return out, nil
}

// TriggerTabWants is the sorted, deduplicated set of (url, selector) pairs the
// principal's ENABLED browser_tab trigger schedules want the browser wiring to
// watch. The MCP client never sees these.
func (s *Store) TriggerTabWants(_ context.Context, principal seam.OpaqueID) ([]seam.BrowserTabWant, error) {
	if err := s.valid(); err != nil {
		return nil, err
	}
	if !validID(principal) {
		return nil, errors.New("heartbeat: trigger wants identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	seen := map[seam.BrowserTabWant]bool{}
	out := []seam.BrowserTabWant{}
	for _, item := range s.schedules {
		if item.PrincipalID != principal || !item.Enabled || item.Trigger == nil || item.Trigger.Kind != seam.HeartbeatTriggerBrowserTab {
			continue
		}
		want := seam.BrowserTabWant{URL: item.Trigger.URI, Selector: item.Trigger.Selector}
		if !seen[want] {
			seen[want] = true
			out = append(out, want)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].URL != out[j].URL {
			return out[i].URL < out[j].URL
		}
		return out[i].Selector < out[j].Selector
	})
	return out, nil
}
