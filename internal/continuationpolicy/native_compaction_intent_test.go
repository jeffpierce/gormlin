package continuationpolicy

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnresolvedNativeCompactionChoosesCanonicalImport(t *testing.T) {
	ev := seam.ContinuationEvidence{NativeCompactionUnresolved: true, History: seam.Transcript{
		Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 4},
		Entries:      []seam.TranscriptEntry{{MessageID: "retained-user-input"}},
	}}
	decision, failure := Decide(context.Background(), ev)
	if failure != nil || decision.Mode != seam.ContinuationImport || decision.Reason != "native_compaction_unresolved_import" ||
		decision.Session != nil || decision.NativeContextCheckpointID != "" {
		t.Fatalf("unresolved compaction did not select ordinary canonical import: decision=%+v failure=%+v", decision, failure)
	}
}
