package conversation

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Conversation notices are kept as "notice" facts in their conversation's
// transcript (notice_durable.go); this book is their in-process view, filled
// per conversation on first use. Repeated occurrences of one condition share a
// notice while keeping their own event identity.
type noticeBook struct {
	mu       sync.Mutex
	byConv   map[seam.OpaqueID][]*seam.ConversationNotice
	byEvent  map[seam.OpaqueID]seam.OpaqueID // event id -> notice id
	sequence float64
	loaded   map[seam.OpaqueID]bool
}

var notices = &noticeBook{byConv: map[seam.OpaqueID][]*seam.ConversationNotice{}, byEvent: map[seam.OpaqueID]seam.OpaqueID{}, loaded: map[seam.OpaqueID]bool{}}

func (s *Store) RecordConversationNotice(ctx context.Context, coord seam.AttachmentCoordinate, notice seam.ConversationNotice, eventID seam.OpaqueID) (seam.ConversationNotice, error) {
	if eventID == "" || notice.Code == "" || notice.Message == "" {
		return notice, admissionProtocol("notice_empty", "An error notice needs its event identity and cause.")
	}
	notices.mu.Lock()
	defer notices.mu.Unlock()
	if err := s.loadNotices(ctx, coord.ConversationID); err != nil {
		return notice, err
	}
	if id, seen := notices.byEvent[eventID]; seen {
		for _, n := range notices.byConv[coord.ConversationID] {
			if n.NoticeID == id {
				return *n, nil
			}
		}
	}
	var target *seam.ConversationNotice
	for _, n := range notices.byConv[coord.ConversationID] {
		if n.Code == notice.Code && n.Message == notice.Message && n.AnchorOperationID == notice.AnchorOperationID {
			target = n
			break
		}
	}
	if target == nil {
		notices.sequence++
		notice.NoticeID, notice.ConversationID, notice.Occurrences = seam.NewOpaqueID(), coord.ConversationID, nil
		notice.Sequence = notices.sequence + 0.5
		target = &notice
		notices.byConv[coord.ConversationID] = append(notices.byConv[coord.ConversationID], target)
	}
	target.Occurrences = append(target.Occurrences, seam.ConversationNoticeOccurrence{EventID: eventID, ObservedAt: time.Now().UTC()})
	notices.byEvent[eventID] = target.NoticeID
	if err := s.keepNotice(ctx, *target); err != nil {
		return *target, err
	}
	notifyState(seam.StateTopicConversationNotices, string(coord.ConversationID), int64(len(target.Occurrences)))
	s.log.Info("conversation.notice.recorded", "module", "conversation", "conversation_id", coord.ConversationID,
		"notice_id", target.NoticeID, "operation_id", target.AnchorOperationID, "code", target.Code, "occurrences", len(target.Occurrences))
	return *target, nil
}

func (s *Store) ListConversationNotices(ctx context.Context, coord seam.AttachmentCoordinate) ([]seam.ConversationNotice, error) {
	notices.mu.Lock()
	defer notices.mu.Unlock()
	if err := s.loadNotices(ctx, coord.ConversationID); err != nil {
		return nil, err
	}
	out := []seam.ConversationNotice{}
	for _, n := range notices.byConv[coord.ConversationID] {
		c := *n
		c.Occurrences = append([]seam.ConversationNoticeOccurrence(nil), n.Occurrences...)
		out = append(out, c)
	}
	return out, nil
}
