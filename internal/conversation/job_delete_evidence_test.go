package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobDeletionRequiresOriginalCommittedContent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		edited    bool
		committed bool
		want      bool
	}{
		{name: "original committed", committed: true, want: true},
		{name: "operator replacement", committed: true, edited: true},
		{name: "uncommitted body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, id, req := localCommitFixture(t)
			input := seam.TextContent("the exact job result")
			item := seam.InboxItem{ItemID: "wake", ConversationID: seam.OpaqueID(id), Origin: "job", SourceRef: "job job-id", Content: input}
			if tc.edited {
				item.EditedBy = "operator"
				item.Content = seam.TextContent("replacement")
			}
			req.UserMessage.Content, _ = json.Marshal(item.Content)
			req.UserMessage.InboxItems = []seam.InboxItem{item}
			if tc.committed {
				if _, err := commitPairCore(context.Background(), req); err != nil {
					t.Fatal(err)
				}
			} else {
				req.UserMessage.ConversationID = id
				if _, _, err := files.AppendMessage(context.Background(), req.UserMessage, 1, "user", req.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			store := &Store{transcriptFiles: files}
			got, err := store.committedOriginalJobResult(context.Background(), seam.OpaqueID(id), "wake", "job job-id", input)
			if err != nil || got != tc.want {
				t.Fatalf("original evidence = %v, want %v: %v", got, tc.want, err)
			}
		})
	}
}
