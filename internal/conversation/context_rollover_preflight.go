package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateRolloverSuccessorSetup checks all present immutable setup evidence
// before appending any missing step. A later committed head is allowed only
// when the exact initial rollover head remains in the retained history.
func validateRolloverSuccessorSetup(ctx context.Context, files *TranscriptFiles, fact rolloverFact) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	succ := fact.View.Successor
	if succ == nil || succ.ConversationID == "" || succ.StandingAgentID == "" || succ.HeadID == "" || succ.Generation < 0 {
		return fmt.Errorf("rollover successor coordinate is incomplete")
	}
	id := string(succ.ConversationID)
	files.mu.Lock()
	defer files.mu.Unlock()
	// state performs Sync and reload for an earlier uncertain write; strict
	// inspection then refuses a torn tail instead of assuming a step is absent.
	if files.uncertain[id] {
		if _, _, _, err := files.state(id); err != nil {
			return err
		}
	}
	path, transcriptID, err := files.path(id)
	if err != nil {
		return err
	}
	state, err := readTranscriptFile(path, id, transcriptID, true)
	if err != nil {
		return fmt.Errorf("inspect rollover successor %s: %w", id, err)
	}
	wantedFact, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	foundFact := false
	var headFact, rootFact bool
	for _, line := range state.ordered {
		if line.Kind != factKinds {
			continue
		}
		switch line.Fact {
		case factRollover:
			if !sameTranscriptJSON(line.Value, wantedFact) {
				return fmt.Errorf("rollover successor %s has conflicting rollover evidence", id)
			}
			foundFact = true
		case factRoot:
			var root ConversationRoot
			if err := json.Unmarshal(line.Value, &root); err != nil {
				return err
			}
			if root.StandingAgentID != string(succ.StandingAgentID) {
				return fmt.Errorf("rollover successor %s belongs to a different standing agent", id)
			}
			rootFact = true
		case factHead:
			var head Head
			if err := json.Unmarshal(line.Value, &head); err != nil {
				return err
			}
			if head.ConversationID != id || head.Generation < int64(succ.Generation) {
				return fmt.Errorf("rollover successor %s has an incompatible initial head", id)
			}
			if head.Generation == int64(succ.Generation) {
				if head.HeadID != string(succ.HeadID) {
					return fmt.Errorf("rollover successor %s has a different initial head", id)
				}
				if fact.View.Bootstrap != "" && head.MessageID != rolloverHandoffEntryIDs(id).assistant {
					return fmt.Errorf("rollover successor %s head names a different handoff", id)
				}
				headFact = true
			}
		case factMeta:
			var meta ConversationMeta
			if err := json.Unmarshal(line.Value, &meta); err != nil {
				return err
			}
			if meta.RootID != "" && meta.RootID != id {
				return fmt.Errorf("rollover successor %s has conflicting root metadata", id)
			}
		}
	}
	if !foundFact {
		return fmt.Errorf("rollover successor %s has no matching rollover fact", id)
	}
	if fact.View.Bootstrap != "" {
		if succ.Generation != 1 {
			return fmt.Errorf("rollover successor %s has incompatible handoff generation", id)
		}
		if err := validateRolloverHandoff(state, transcriptID, fact); err != nil {
			return err
		}
	} else if succ.Generation != 0 {
		return fmt.Errorf("rollover successor %s has no handoff for its initial generation", id)
	}
	projection, err := projectCommitted(id, state.ordered)
	if err != nil {
		return fmt.Errorf("inspect rollover successor %s heads: %w", id, err)
	}
	if len(projection.heads) > 0 {
		if !rootFact {
			return fmt.Errorf("rollover successor %s has a head without its owner", id)
		}
		matched := false
		for _, head := range projection.heads {
			if head.HeadID == string(succ.HeadID) && head.Generation == int64(succ.Generation) {
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("rollover successor %s does not retain its initial head", id)
		}
	} else if headFact {
		return fmt.Errorf("rollover successor %s initial head is not committed", id)
	}
	return nil
}

func validateRolloverHandoff(state *transcriptFileState, transcriptID string, fact rolloverFact) error {
	id := string(fact.View.Successor.ConversationID)
	ids := rolloverHandoffEntryIDs(id)
	texts := []struct{ role, messageID, text string }{{"user", ids.user, fact.View.Bootstrap}, {"assistant", ids.assistant, rolloverHandoffAck}}
	for _, item := range texts {
		prior, exists := state.byID[messageEntryID(id, 1, item.role)]
		if !exists {
			continue
		}
		content, err := encodeContent(contentPtr(item.text))
		if err != nil {
			return err
		}
		at := fact.View.UpdatedAt.UTC()
		message := &TranscriptFileMessage{MessageID: item.messageID, ConversationID: id, Generation: 1, Role: item.role,
			Outcome: seam.OutcomeCompleted, CreatedAt: at, Content: content,
			Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: "context.rollover", ConversationID: fact.View.Predecessor.ConversationID}}
		wanted := transcriptFileLine{Version: transcriptFileVersion, EntryID: messageEntryID(id, 1, item.role), Kind: "message", ConversationID: id,
			TranscriptID: transcriptID, ConversationGeneration: 1, Role: item.role, At: at, Message: message}
		if prior.Message == nil || prior.Message.MessageID != item.messageID || !prior.At.Equal(at) || !prior.Message.CreatedAt.Equal(at) || !sameTranscriptLine(prior, wanted) {
			return fmt.Errorf("rollover successor %s has conflicting %s handoff evidence", id, item.role)
		}
	}
	return nil
}
