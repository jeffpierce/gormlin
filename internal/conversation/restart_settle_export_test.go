package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestartSettleFixture is the restarted-children profile the executor test in
// package conversation_test boots from: three children of an earlier process
// (one with a retained provider result, one with a retained refusal, one with
// legacy history only a person can reconcile) and a parent of size bytes.
type RestartSettleFixture struct {
	Parent  seam.OpaqueID
	Origins []seam.OpaqueID
}

func NewRestartSettleFixtureForTest(t *testing.T, size int64) (*Store, RestartSettleFixture) {
	t.Helper()
	s, _, manifest := restartHistoryFixture(t, context.Background(), size)
	fixture := RestartSettleFixture{Parent: manifest.Parent.ConversationID}
	for _, entry := range manifest.Entries {
		fixture.Origins = append(fixture.Origins, entry.Admission.WorkOriginID)
	}
	return s, fixture
}

// AppendTurnForTest appends one short ordinary turn to a conversation.
func AppendTurnForTest(ctx context.Context, s *Store, conversation seam.OpaqueID, generation int64) error {
	content, _ := json.Marshal(seam.TextContent("a short turn while other work runs"))
	_, err := s.transcriptFiles.AppendCopiedMessages(ctx, string(conversation), []Message{{MessageID: string(seam.NewOpaqueID()),
		ConversationID: string(conversation), Generation: generation, Role: "user", Content: content, CreatedAt: time.Now().UTC()}})
	return err
}

// CapturedResultsForTest counts the results captured for a child origin.
func CapturedResultsForTest(t *testing.T, s *Store, origin seam.OpaqueID) int {
	t.Helper()
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for _, obs := range st.results {
		if obs.ChildWorkOriginID == origin {
			n++
		}
	}
	return n
}
