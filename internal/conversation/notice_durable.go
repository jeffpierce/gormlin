package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factNotice is a conversation notice as of one occurrence: the whole notice,
// appended to its conversation's transcript each time it is recorded. The last
// line for a notice id is the notice.
const factNotice = "notice"

// loadNotices refills the notice book for one conversation from its notice
// facts, once per process. The caller holds notices.mu.
func (s *Store) loadNotices(ctx context.Context, conversationID seam.OpaqueID) error {
	if notices.loaded[conversationID] {
		return nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	history, err := files.FactHistory(ctx, string(conversationID), factNotice)
	if err != nil {
		return err
	}
	var rebuilt []*seam.ConversationNotice
	for _, raw := range history {
		var n seam.ConversationNotice
		if err = json.Unmarshal(raw, &n); err != nil {
			return err
		}
		replaced := false
		for i, have := range rebuilt {
			if have.NoticeID == n.NoticeID {
				rebuilt[i], replaced = &n, true
				break
			}
		}
		if !replaced {
			rebuilt = append(rebuilt, &n)
		}
		notices.sequence = math.Max(notices.sequence, math.Floor(n.Sequence))
	}
	byEvent := map[seam.OpaqueID]seam.OpaqueID{}
	for _, n := range rebuilt {
		for _, occurrence := range n.Occurrences {
			if prior, ok := byEvent[occurrence.EventID]; ok && prior != n.NoticeID {
				return fmt.Errorf("conversation notice event %s has conflicting saved identities", occurrence.EventID)
			}
			byEvent[occurrence.EventID] = n.NoticeID
		}
	}
	notices.byConv[conversationID], notices.byEvent[conversationID] = rebuilt, byEvent
	notices.loaded[conversationID] = true
	s.log.Info("conversation.notice.rebuilt", "module", "conversation", "conversation_id", conversationID,
		"notices", len(rebuilt))
	return nil
}

// keepNotice appends the notice's current state to its conversation's transcript.
func (s *Store) keepNotice(ctx context.Context, n seam.ConversationNotice) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	return files.AppendFact(ctx, string(n.ConversationID), factNotice, n)
}
