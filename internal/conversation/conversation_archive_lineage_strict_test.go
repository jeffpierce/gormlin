package conversation

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchiveLineageRejectsTornAndConflictingEvidence(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		for _, damage := range []string{"target_torn", "predecessor_torn", "conflicting_links"} {
			t.Run(action+"/"+damage, func(t *testing.T) {
				ctx := context.Background()
				s, predecessor, successor := rehomeFixture(t)
				s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
				other, err := createRootWithTitleSource(ctx, "agent", "Unaffected", "manual")
				if err != nil {
					t.Fatal(err)
				}
				target := predecessor.ConversationID
				if damage != "target_torn" {
					retainedRolloverLink(t, s.transcriptFiles, "first-link", predecessor, successor)
					target = successor.ConversationID
				}
				if damage == "conflicting_links" {
					another, createErr := createRootWithTitleSource(ctx, "agent", "Other parent", "manual")
					if createErr != nil {
						t.Fatal(createErr)
					}
					retainedRolloverLink(t, s.transcriptFiles, "second-link", another, successor)
				} else {
					path, _, pathErr := s.transcriptFiles.path(string(predecessor.ConversationID))
					if pathErr != nil {
						t.Fatal(pathErr)
					}
					f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
					if openErr != nil {
						t.Fatal(openErr)
					}
					if _, err = f.WriteString(`{"kind":"fact","fact":"rollover"`); err != nil {
						t.Fatal(err)
					}
					if err = f.Close(); err != nil {
						t.Fatal(err)
					}
				}
				targetPath, _, err := s.transcriptFiles.path(string(target))
				if err != nil {
					t.Fatal(err)
				}
				before, err := os.ReadFile(targetPath)
				if err != nil {
					t.Fatal(err)
				}
				cmd := seam.ConversationArchiveCommand{ConversationID: target}
				if action == "archive" {
					_, err = s.ArchiveConversation(ctx, cmd)
				} else {
					_, err = s.DeleteConversation(ctx, cmd)
				}
				if err == nil || !strings.Contains(err.Error(), "rollover") {
					t.Fatalf("%s %s accepted or gave unrelated error: %v", action, damage, err)
				}
				after, err := os.ReadFile(targetPath)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("refused action changed target: %v", err)
				}
				if _, err = s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: other.ConversationID}); err != nil {
					t.Fatalf("unrelated conversation could not be archived: %v", err)
				}
			})
		}
	}
}
