package conversation

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDeletedArchivedChildInvalidatesRefusalParents(t *testing.T) {
	old := stateSink.Load()
	sink := &refusalTestSink{}
	stateSink.Store(&stateSinkBox{sink: sink})
	t.Cleanup(func() { stateSink.Store(old) })
	raw, err := json.Marshal(childOriginRecord{CaptureRefusals: []seam.ChildResultCaptureRefusal{
		{ParentConversationID: "one", Sequence: 1}, {ParentConversationID: "one", Sequence: 2}, {ParentConversationID: "two", Sequence: 3},
	}})
	if err != nil {
		t.Fatal(err)
	}
	(&Store{}).JobDeleted(jobfiles.Job{ID: "archived-child", Kind: childJobKind, Body: raw})
	seen := map[string]int{}
	for _, scope := range sink.scopes {
		seen[scope]++
	}
	if len(seen) != 2 || seen["one"] != 1 || seen["two"] != 1 {
		t.Fatalf("refusal parent invalidations = %v", sink.scopes)
	}
}
