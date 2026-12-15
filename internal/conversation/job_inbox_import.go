package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Pre-queue job deliveries lived only in the parent's transcript. A receipt
// already owns the item. Import its outstanding command without publishing a
// work frame or allocating another item. An archived chat is left cold until
// unarchive signals the next recovery pass.
func (p *JobResultPublisher) importLegacyJobWake(ctx context.Context, row seam.JobResultOutboxRecord) error {
	jobPublishMu.Lock()
	defer jobPublishMu.Unlock()
	if p.offline[row.ResultID] {
		return nil
	}
	s := p.store
	pub := row.Publication
	dest := pub.Wake.Destination
	if dest.ConversationID == "" {
		dest = row.Result.Parent.Conversation
	}
	place, err := s.PlaceConversation(ctx, dest.ConversationID)
	if err != nil || place != ConversationPlacementActive {
		return err
	}
	if err = s.restoreBeforeTransfer(ctx, func(r *inboxReplay) bool {
		return r.Job != nil && (r.Admission == nil || r.Admission.CommandID == row.ResultID)
	}); err != nil {
		return err
	}
	if _, queued := s.queuedJobPublication(row.ResultID); queued {
		return nil
	}
	producer, err := s.openProducerForIdentity(ctx, pub.Wake.Producer)
	if err != nil {
		return err
	}
	request := seam.WakeCreateCommand{CommandID: row.ResultID, Source: dest}
	_, disposition, err := s.publishDurableJobWake(ctx, producer, request, true, MergeWakeAttribution{}, nil, &row)
	if err != nil {
		return err
	}
	if disposition == "offline" {
		if p.offline == nil {
			p.offline = make(map[seam.OpaqueID]bool)
		}
		p.offline[row.ResultID] = true
		return nil
	}
	if disposition != "pending" {
		if err = s.enrollJobResult(ctx, row.Result.Source, *pub); err != nil {
			return err
		}
	}
	s.log.Info("legacy job wake imported", "module", "conversation", "job_id", row.Result.Source.JobID, "item_id", pub.Wake.WorkOriginID,
		"receipt_id", pub.ReceiptID, "disposition", disposition)
	return nil
}

// Only a matching queued command can put a legacy item back. Stop at its
// preparation, even across a compaction, and fold its claim attempts in order.
func (s *Store) legacyJobWakeReplay(ctx context.Context, dest seam.ConversationCoordinate, pub *seam.JobResultPublication) (jobWakeReplay, error) {
	replay := jobWakeReplay{published: pub}
	f, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return replay, err
	}
	chain, err := s.InboxConversations(ctx, dest)
	if err != nil {
		return replay, err
	}
	item := pub.Wake.WorkOriginID
	var claims inboxClaimHistory
	for _, coord := range chain {
		id := coord.ConversationID
		if err = ctx.Err(); err != nil {
			return replay, err
		}
		path, _, err := f.path(string(id))
		if err != nil {
			return replay, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return replay, err
		}
		var rows []jobWakeFact
		read, err := scanFactsBackward(path, info.Size(), olderFloorReadBytes, func(name string, value json.RawMessage) bool {
			if name != jobResultWakeFact {
				return true
			}
			var fact jobWakeFact
			if json.Unmarshal(value, &fact) != nil || fact.ItemID != item {
				return true
			}
			rows = append(rows, fact)
			return fact.Phase != "prepared"
		})
		if err != nil {
			return replay, fmt.Errorf("read legacy job wake in %s: %w", id, err)
		}
		if read >= olderFloorReadBytes && read < info.Size() && (len(rows) == 0 || rows[len(rows)-1].Phase != "prepared") {
			s.log.Warn("legacy inbox exceeds online conversion limit", "module", "conversation", "conversation_id", id, "item_id", item, "bytes_read", read, "effect", "the job retains its original publication. Run tools/upgradeinbox on the stopped profile")
			replay.disposition = "offline"
			return replay, nil
		}
		slices.Reverse(rows)
		for _, fact := range rows {
			replay.observeLegacy(id, fact, &claims)
		}
	}
	switch {
	case replay.withdrawn:
		replay.disposition = "withdrawn"
	case claims.claimed(item):
		replay.disposition = "claimed"
	case replay.prepared == nil:
		replay.disposition = "retained"
	}
	return replay, nil
}

func (r *jobWakeReplay) observeLegacy(id seam.OpaqueID, fact jobWakeFact, claims *inboxClaimHistory) {
	switch fact.Phase {
	case "prepared":
		if fact.Command != nil && r.prepared == nil {
			r.prepared = &fact
		}
	case "claimed", "claim_aborted":
		claims.observe(id, fact.ItemID, fact.OperationID, fact.ClaimID, fact.Boundary, fact.Sequence, fact.Phase == "claim_aborted")
	case "withdrawn":
		r.withdrawn = true
	}
}
