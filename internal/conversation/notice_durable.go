package conversation

import (
	"context"
	"encoding/json"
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
	for _, raw := range history {
		var n seam.ConversationNotice
		if err = json.Unmarshal(raw, &n); err != nil {
			return err
		}
		replaced := false
		for i, have := range notices.byConv[conversationID] {
			if have.NoticeID == n.NoticeID {
				notices.byConv[conversationID][i], replaced = &n, true
				break
			}
		}
		if !replaced {
			notices.byConv[conversationID] = append(notices.byConv[conversationID], &n)
		}
		notices.sequence = math.Max(notices.sequence, math.Floor(n.Sequence))
	}
	for _, n := range notices.byConv[conversationID] {
		for _, occurrence := range n.Occurrences {
			notices.byEvent[occurrence.EventID] = n.NoticeID
		}
	}
	notices.loaded[conversationID] = true
	s.log.Info("conversation.notice.rebuilt", "module", "conversation", "conversation_id", conversationID,
		"notices", len(notices.byConv[conversationID]))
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
