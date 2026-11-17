package conversation

import (
	"context"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Archive and delete of the picked conversation proceed whatever the rollover
// records around it say: a torn final line is ignored like every reader
// ignores it, two records for one successor resolve to the later one, and
// the action covers the picked conversation only.
func TestArchiveLineageFollowsRecordedLinks(t *testing.T) {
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
				var kept seam.OpaqueID = predecessor.ConversationID
				if damage == "conflicting_links" {
					another, createErr := createRootWithTitleSource(ctx, "agent", "Other parent", "manual")
					if createErr != nil {
						t.Fatal(createErr)
					}
					retainedRolloverLink(t, s.transcriptFiles, "second-link", another, successor)
					kept = another.ConversationID
				} else {
					tearTranscriptTail(t, s.transcriptFiles, string(predecessor.ConversationID))
				}
				if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
					t.Fatal(err)
				}
				if damage == "conflicting_links" {
					lineage, lineageErr := s.archiveWorkLineage(ctx, target)
					if lineageErr != nil || len(lineage) != 2 || lineage[0] != target || lineage[1] != kept {
						t.Fatalf("lineage over two records for one successor: %v %v", lineage, lineageErr)
					}
				}
				cmd := seam.ConversationArchiveCommand{ConversationID: target}
				if action == "archive" {
					_, err = s.ArchiveConversation(ctx, cmd)
				} else {
					_, err = s.DeleteConversation(ctx, cmd)
				}
				if err != nil {
					t.Fatalf("%s %s refused: %v", action, damage, err)
				}
				if target != kept {
					path, _, pathErr := s.transcriptFiles.path(string(kept))
					if pathErr != nil {
						t.Fatal(pathErr)
					}
					if _, statErr := os.Stat(path); statErr != nil {
						t.Fatalf("%s of %s reached its predecessor %s: %v", action, target, kept, statErr)
					}
				}
				if _, err = s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: other.ConversationID}); err != nil {
					t.Fatalf("unrelated conversation could not be archived: %v", err)
				}
			})
		}
	}
}
