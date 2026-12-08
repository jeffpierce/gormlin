package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// completeRolloverSuccessor makes the successor a conversation once its
// rollover fact is the first line of its transcript: root, head and meta
// facts, then the predecessor's model choice and workspace. Each step runs
// only when the successor does not state it yet, so the commit and the boot
// settlement of a commit that stopped half-way share this one path. A step the
// successor already states is left as it is, whatever it says; the handoff
// append itself refuses an entry that differs from the one it would write. It
// returns the steps it wrote.
func (s *Store) completeRolloverSuccessor(ctx context.Context, files *TranscriptFiles, fact rolloverFact) ([]string, error) {
	succ := fact.View.Successor
	if succ == nil {
		return nil, fmt.Errorf("rollover %s has no successor", fact.View.CommandID)
	}
	id, at := string(succ.ConversationID), fact.View.UpdatedAt
	var done []string
	var root ConversationRoot
	if found, err := files.ReadFact(ctx, id, factRoot, &root); err != nil {
		return done, err
	} else if !found {
		if err = files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: string(succ.StandingAgentID), CreatedAt: at, AdmissionCoverageVersion: 1, OperatorGrantCoverage: 1, RolloverPredecessor: fact.View.Predecessor.ConversationID}); err != nil {
			return done, err
		}
		done = append(done, "root")
	}
	var head Head
	if found, err := files.ReadFact(ctx, id, factHead, &head); err != nil {
		return done, err
	} else if !found {
		generation, messageID := int64(0), ""
		if fact.View.Bootstrap != "" {
			if messageID, err = s.writeRolloverHandoff(ctx, files, fact); err != nil {
				return done, err
			}
			generation = 1
			done = append(done, "handoff")
		}
		if err = files.AppendFact(ctx, id, factHead, makeHead(id, string(succ.HeadID), generation, messageID, at)); err != nil {
			return done, err
		}
		done = append(done, "head")
	} else {
		noteRolloverSetupPresent(fact, head)
	}
	var meta ConversationMeta
	if found, err := files.ReadFact(ctx, id, factMeta, &meta); err != nil {
		return done, err
	} else if !found {
		if err = files.AppendFact(ctx, id, factMeta, ConversationMeta{Title: fact.Title, TitleSource: fact.TitleSource, Revision: 1, RootID: id}); err != nil {
			return done, err
		}
		done = append(done, "meta")
	}
	if _, found, err := loadConversationChoice(ctx, succ.ConversationID); err != nil {
		return done, err
	} else if !found {
		if copied, err := copyRolloverModelChoice(ctx, files, fact.View.Predecessor.ConversationID, succ.ConversationID); err != nil {
			return done, err
		} else if copied != nil {
			done = append(done, "model_choice")
		}
	}
	if own, err := readWorkspace(ctx, succ.ConversationID); err != nil {
		return done, err
	} else if own.Revision == 0 {
		before, err := readWorkspace(ctx, fact.View.Predecessor.ConversationID)
		if err != nil {
			return done, err
		}
		if before.Revision != 0 {
			if err = copyRolloverWorkspace(ctx, fact.View.Predecessor.ConversationID, succ.ConversationID); err != nil {
				return done, err
			}
			done = append(done, "workspace")
		}
	}
	return done, nil
}

// noteRolloverSetupPresent reports, once per successor in this process, that
// the successor already has its head, so no handoff or head is written. The
// head it has is not compared with the handoff the rollover would write.
func noteRolloverSetupPresent(fact rolloverFact, head Head) {
	succ := fact.View.Successor
	handoff := ""
	if fact.View.Bootstrap != "" {
		handoff = rolloverHandoffEntryIDs(string(succ.ConversationID)).assistant
	}
	noteRolloverOnce(slog.LevelInfo, "setup_present\x00"+string(succ.ConversationID), "conversation.context_rollover.successor_setup_present",
		"command_id", fact.View.CommandID, "predecessor_conversation_id", fact.View.Predecessor.ConversationID,
		"successor_conversation_id", succ.ConversationID, "head_id", head.HeadID, "head_generation", head.Generation,
		"head_message_id", head.MessageID, "handoff_message_id", handoff, "decision", "the successor's head is kept; no handoff or head is written")
}

// settleRolloverSuccessor is the boot half: a committed rollover whose
// successor was not finished (the host stopped between the rollover fact and
// the successor's own facts) is finished here and the repair is a receipt.
func (s *Store) settleRolloverSuccessor(ctx context.Context, files *TranscriptFiles, fact rolloverFact) error {
	if fact.Title == "" {
		return nil // written after the successor's own facts, so the successor is complete
	}
	done, err := s.completeRolloverSuccessor(ctx, files, fact)
	if err != nil {
		s.log.Error("conversation.context_rollover.successor_settle_failed", "module", "conversation", "command_id", fact.View.CommandID,
			"successor_conversation_id", fact.View.Successor.ConversationID, "steps_written", strings.Join(done, ","), "cause", err.Error())
		return fmt.Errorf("settle rollover successor %s: %w", fact.View.Successor.ConversationID, err)
	}
	if len(done) > 0 {
		s.log.Info("conversation.context_rollover.successor_settled", "receipt", true, "module", "conversation", "command_id", fact.View.CommandID,
			"successor_conversation_id", fact.View.Successor.ConversationID, "steps_written", strings.Join(done, ","))
	}
	return nil
}
