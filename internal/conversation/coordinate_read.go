package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// loadCoordinate reads only what a conversation's coordinate needs: the head fact and the
// root fact (owner). It never reads the messages or continuation evidence, so the
// scoped reads that only need the coordinate (frames, notices, model choice, inbox, context
// status) stay cheap however long the conversation is.
func loadCoordinate(ctx context.Context, l *homes.Homes, conversationID string) (headID string, generation int64, standingAgentID string, err error) {
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return "", 0, "", err
	}
	head, err := transcriptHead(ctx, files, conversationID)
	if err != nil {
		return "", 0, "", err
	}
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, conversationID, factRoot, &root); err != nil {
		return "", 0, "", err
	}
	return head.HeadID, int64(head.Generation), root.StandingAgentID, nil
}
