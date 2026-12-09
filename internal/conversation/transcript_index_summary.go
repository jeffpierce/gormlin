package conversation

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The summary root points at a compact working checkpoint ("fold") and
// consecutively numbered delta pages. A writer can publish one small delta
// and the new root, then compact into "fold" without reopening body lines.
type transcriptIndexSummaryRoot struct {
	Checkpoint int
	Through    int
}

func indexedSummaryDeltaKey(sequence int) string { return "delta/" + strconv.Itoa(sequence) }

type summaryQueueEvidence struct {
	Op      string
	ItemID  seam.OpaqueID
	HasItem bool
	Epoch   seam.OpaqueID
}

// transcriptIndexSummaryDelta contains only metadata needed by the boot fold.
// Published contains the two entry IDs newly committed by this line, if any.
type transcriptIndexSummaryDelta struct {
	Ordinal      int
	Kind         string
	EntryID      string
	Operation    string
	Queue        *summaryQueueEvidence
	QueueError   string
	Hold         *policyHoldFact
	HoldError    string
	Choice       *bool
	Wake         json.RawMessage
	Rollover     bool
	Discord      bool
	MessageItems []seam.OpaqueID
	Published    []string
}

func indexedSummaryDelta(complete transcriptIndexCompleteLine, published []string) (transcriptIndexSummaryDelta, bool) {
	line := complete.Line
	d := transcriptIndexSummaryDelta{Ordinal: complete.Position.Ordinal, Published: published}
	switch line.Kind {
	case "admission", "result":
		d.Kind, d.Operation = line.Kind, line.OperationID
		return d, true
	case "message":
		if line.Message != nil {
			for _, item := range line.Message.InboxItems {
				d.MessageItems = append(d.MessageItems, item.ItemID)
			}
			if work := line.Message.WorkingTurns; work != nil {
				for _, turn := range work.Turns {
					for _, link := range turn.ControlLinks {
						if link.InboxItemID != "" {
							d.MessageItems = append(d.MessageItems, link.InboxItemID)
						}
					}
				}
			}
		}
		if len(d.MessageItems) > 0 {
			d.EntryID = line.EntryID
		}
	case factKinds:
		switch {
		case line.Fact == factInboxQueue:
			var queue inboxQueueLine
			if err := json.Unmarshal(line.Value, &queue); err != nil {
				d.QueueError = fmt.Sprintf("decode inbox_queue line %s: %v", line.EntryID, err)
			} else {
				d.Queue = &summaryQueueEvidence{Op: queue.Op, ItemID: queue.ItemID, HasItem: queue.Item != nil}
				if queue.Replay != nil {
					d.Queue.Epoch = queue.Replay.Epoch
				}
			}
		case line.Fact == factPolicyHold:
			var hold policyHoldFact
			if err := json.Unmarshal(line.Value, &hold); err != nil {
				d.HoldError = fmt.Sprintf("decode policy hold fact: %v", err)
			} else {
				// Only the open/ruling shape is used by the summary.
				d.Hold = &policyHoldFact{Kind: hold.Kind, ParkID: hold.ParkID}
				if hold.Opened != nil {
					d.Hold.Opened = new(policyHoldOpened)
				}
				if hold.Ruling != nil {
					d.Hold.Ruling = new(policyRulingFact)
				}
			}
		case line.Fact == modelChoiceFactName:
			var value modelChoiceFact
			valid := json.Unmarshal(line.Value, &value) == nil
			d.Choice = &valid
		case line.Fact == wakeSequenceFact:
			d.Wake = line.Value
		case line.Fact == factRollover:
			d.Rollover, d.EntryID = true, line.EntryID
		case isDiscordFact(line.Fact):
			d.Discord = true
		}
	}
	return d, len(published) > 0 || len(d.MessageItems) > 0 || d.Queue != nil || d.QueueError != "" ||
		d.Hold != nil || d.HoldError != "" || d.Choice != nil || d.Wake != nil || d.Rollover || d.Discord
}

type summaryQueueRow struct {
	Count, Position int
	Epoch           seam.OpaqueID
}

type transcriptIndexSummaryFold struct {
	Ordinal     int
	Admissions  map[string]int
	Open        map[string]int
	Terminal    map[string]bool
	Holds       map[seam.OpaqueID]bool
	HoldOrder   []seam.OpaqueID
	HoldsUnread string
	Queues      map[seam.OpaqueID]summaryQueueRow
	Waiting     map[seam.OpaqueID]int
	Settled     map[seam.OpaqueID]bool
	Committed   map[seam.OpaqueID]bool
	Pending     map[string][]seam.OpaqueID
	InboxUnread string
	Rollovers   []string
	Choice      bool
	Wake        json.RawMessage
	Discord     int
}

func newTranscriptIndexSummaryFold() *transcriptIndexSummaryFold {
	return &transcriptIndexSummaryFold{
		Admissions: map[string]int{}, Open: map[string]int{}, Terminal: map[string]bool{},
		Holds: map[seam.OpaqueID]bool{}, Queues: map[seam.OpaqueID]summaryQueueRow{},
		Waiting: map[seam.OpaqueID]int{}, Settled: map[seam.OpaqueID]bool{},
		Committed: map[seam.OpaqueID]bool{}, Pending: map[string][]seam.OpaqueID{},
	}
}

func (s *transcriptIndexSummaryFold) apply(d transcriptIndexSummaryDelta) {
	s.Ordinal = d.Ordinal
	switch d.Kind {
	case "admission":
		if _, found := s.Admissions[d.Operation]; !found {
			s.Admissions[d.Operation] = d.Ordinal
			if !s.Terminal[d.Operation] {
				s.Open[d.Operation] = d.Ordinal
			}
		}
	case "result":
		s.Terminal[d.Operation] = true
		delete(s.Open, d.Operation)
	}
	if d.Queue != nil {
		s.applyQueue(*d.Queue)
	}
	if s.InboxUnread == "" && d.QueueError != "" {
		s.InboxUnread = d.QueueError
	}
	hold := summaryFold{holds: s.Holds, holdOrder: s.HoldOrder, holdsUnread: s.HoldsUnread}
	if hold.holdsUnread == "" {
		if d.Hold != nil {
			hold.foldHold(*d.Hold)
		} else {
			hold.holdsUnread = d.HoldError
		}
		s.HoldOrder, s.HoldsUnread = hold.holdOrder, hold.holdsUnread
	}
	if len(d.MessageItems) > 0 {
		s.Pending[d.EntryID] = d.MessageItems
	}
	for _, entry := range d.Published {
		for _, id := range s.Pending[entry] {
			s.Committed[id] = true
			delete(s.Waiting, id)
		}
		delete(s.Pending, entry)
	}
	if d.Choice != nil {
		s.Choice = *d.Choice
	}
	if d.Wake != nil {
		s.Wake = d.Wake
	}
	if d.Rollover {
		s.Rollovers = append(s.Rollovers, d.EntryID)
	}
	if d.Discord {
		s.Discord++
	}
}

func (s *transcriptIndexSummaryFold) applyQueue(q summaryQueueEvidence) {
	if q.Op == inboxLineSettle {
		s.Settled[q.ItemID] = true
		delete(s.Waiting, q.ItemID)
		return
	}
	if !q.HasItem {
		return
	}
	row := s.Queues[q.ItemID]
	if row.Count == 0 {
		row.Position = len(s.Queues)
		if !s.Settled[q.ItemID] && !s.Committed[q.ItemID] {
			s.Waiting[q.ItemID] = row.Position
		}
	}
	row.Count++
	row.Epoch = q.Epoch
	s.Queues[q.ItemID] = row
}

func orderedSummaryKeys[K ~string](positions map[K]int) []string {
	keys := make([]K, 0, len(positions))
	for id := range positions {
		keys = append(keys, id)
	}
	sort.Slice(keys, func(i, j int) bool { return positions[keys[i]] < positions[keys[j]] })
	var out []string
	for _, id := range keys {
		out = append(out, string(id))
	}
	return out
}

func (s *transcriptIndexSummaryFold) summary(id string, catalog transcriptIndexCatalog, lines int) *transcriptSummary {
	out := &transcriptSummary{Version: transcriptSummaryVersion, Lines: lines, Choice: s.Choice,
		OpenAdmissions: orderedSummaryKeys(s.Open), HoldsUnread: s.HoldsUnread, DiscordFacts: s.Discord, Wake: s.Wake}
	facts, err := catalog.facts(seam.OpaqueID(id))
	if err != nil {
		out.FactsErr = factsErrorOf(err)
	} else {
		out.Facts = &facts
	}
	if root, _ := catalog.root(); root != nil {
		out.Root, out.Owner = true, &root.StandingAgentID
	}
	meta, _ := catalog.meta(id)
	out.Meta = meta != nil
	committedErr := catalog.committedError()
	if committedErr == nil {
		out.Head = catalog.Head
	}
	for _, park := range s.HoldOrder {
		if !s.Holds[park] {
			out.OpenHolds = append(out.OpenHolds, string(park))
		}
	}
	if len(s.Queues) > 0 {
		switch {
		case s.InboxUnread != "":
			out.InboxUnread = s.InboxUnread
		case committedErr != nil:
			out.InboxUnread = committedErr.Error()
		default:
			out.WaitingInbox = orderedSummaryKeys(s.Waiting)
		}
	}
	out.InboxQueueCounts = make(map[string]int, len(s.Queues))
	out.InboxQueuePositions = make(map[string]int, len(s.Queues))
	out.InboxReplayEpochPositions = make(map[string]int)
	for id, row := range s.Queues {
		out.InboxQueueCounts[string(id)] = row.Count
		out.InboxQueuePositions[string(id)] = row.Position
		if row.Epoch != "" {
			if pos, found := out.InboxReplayEpochPositions[string(row.Epoch)]; !found || row.Position < pos {
				out.InboxReplayEpochPositions[string(row.Epoch)] = row.Position
			}
		}
	}
	return out
}
