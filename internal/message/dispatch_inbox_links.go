package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// initialWorkingTurn is the sequence-0 user row of a turn: the accepted input.
// A turn that started from inbox items also carries one control link per item,
// so context planning attributes each block to the item's own origin and
// SourceRef, as it does for items delivered at a tool boundary.
func initialWorkingTurn(cmd seam.SendCommand, log *slog.Logger) seam.WorkingTurn {
	turn := seam.WorkingTurn{Sequence: 0, Role: seam.WorkingTurnUser, Content: cloneContent(cmd.Input)}
	if len(cmd.InboxBatch) == 0 {
		return turn
	}
	// Block ranges are only true against the batch's own layout; an input that
	// is not that layout gets no links rather than wrong ones.
	if want := len(seam.InboxContent(cmd.InboxBatch).Blocks); want != len(cmd.Input.Blocks) {
		if log != nil {
			log.Warn("message: inbox batch does not match the accepted input", "decision_point", "inbox_start_links",
				"item_count", len(cmd.InboxBatch), "input_blocks", len(cmd.Input.Blocks), "batch_blocks", want,
				"effect", "sequence-0 blocks carry no per-item attribution")
		}
		return turn
	}
	turn.ControlLinks = startInboxLinks(cmd.InboxBatch)
	return turn
}

// withStartLinks returns working with sequence 0 carrying the accepted batch's
// links when it has none. The durable working-turn reader rebuilds sequence 0
// from the accepted input alone (conversation/working_turns.go readWorkingTurns),
// while the checkpoint holds the in-memory row initialWorkingTurn built, so a
// restored inbox-started turn would otherwise differ from its checkpoint.
// Content is untouched: the restore comparison still checks it.
func withStartLinks(working *seam.WorkingTurnSequence, cmd seam.SendCommand) *seam.WorkingTurnSequence {
	if working == nil || len(working.Turns) == 0 || working.Turns[0].Sequence != 0 || len(working.Turns[0].ControlLinks) != 0 {
		return working
	}
	links := initialWorkingTurn(cmd, nil).ControlLinks
	if len(links) == 0 {
		return working
	}
	out := *working
	out.Turns = append([]seam.WorkingTurn(nil), working.Turns...)
	out.Turns[0].ControlLinks = links
	return &out
}

// startInboxLinks mirrors the per-item link written by
// conversation/inbox_delivery.go:75-85 (tool-boundary delivery), except for the
// delivery boundary and receipt fields: this batch is the turn's accepted
// input, not a boundary delivery. Block ranges follow seam.InboxContent's
// layout of the whole batch: a leading child-result digest, one combined
// image-failure note placed before the first real item (or last), and an
// optional label block before each item's own blocks. A host image note owns no
// block of its own, so its link has a zero count.
func startInboxLinks(items []seam.InboxItem) []seam.WorkingTurnControlLink {
	if len(items) == 0 {
		return nil
	}
	pos := 0
	if _, ok := seam.ChildResultDigest(items); ok {
		pos++
	}
	links := make([]seam.WorkingTurnControlLink, 0, len(items))
	notes, noteBlock := false, false
	for _, item := range items {
		link := seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxEditedBy: item.EditedBy, InboxProvenance: item.Provenance,
			InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef, InboxChildResult: item.ChildResult, InboxTransport: item.Transport}
		if item.IsHostImageNote() {
			notes = true
			links = append(links, link)
			continue
		}
		if notes && !noteBlock {
			noteBlock = true
			pos++
		}
		if item.AgentMessage != nil || item.Origin != seam.InboxOriginOperator || item.SourceRef != "" {
			pos++ // the "Message from ..." label
		}
		link.InboxBlockStart, link.InboxBlockCount = pos, len(item.Content.Blocks)
		pos += len(item.Content.Blocks)
		links = append(links, link)
	}
	return links
}
