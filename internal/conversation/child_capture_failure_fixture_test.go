package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type captureFixtureResult struct {
	observation seam.ChildResultObservation
	err         error
}

type captureProjectionSink struct {
	state *childState
	seen  atomic.Bool
}

// This fixture moves only its temporary job after the atomic capture write,
// verifying result and state were saved together without a second settlement.
// Capture saves result and state with one pinned exact replacement, so the
// signal is that replacement's committed notice for the child's own job.
type captureSettlementFault struct {
	armed        atomic.Bool
	settleFailed atomic.Bool
	path         string
	jobID        string
	result       chan error
}

const capturePinnedReplaceNotice = "job file replaced after exact comparison"

func (f *captureSettlementFault) Enabled(context.Context, slog.Level) bool { return true }
func (f *captureSettlementFault) WithAttrs([]slog.Attr) slog.Handler       { return f }
func (f *captureSettlementFault) WithGroup(string) slog.Handler            { return f }
func (f *captureSettlementFault) Handle(_ context.Context, record slog.Record) error {
	if record.Message == capturePinnedReplaceNotice && recordJobID(record) == f.jobID && f.armed.CompareAndSwap(true, false) {
		f.result <- os.Rename(f.path, f.path+".settlement-fixture")
	}
	if record.Message == "conversation.child.job_settle_failed" {
		f.settleFailed.Store(true)
	}
	return nil
}

func recordJobID(record slog.Record) string {
	id := ""
	record.Attrs(func(a slog.Attr) bool {
		if a.Key == "job_id" {
			id = a.Value.String()
			return false
		}
		return true
	})
	return id
}

func (sink *captureProjectionSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs || !childCloseoutMu.TryLock() {
		return
	}
	defer childCloseoutMu.Unlock()
	if !sink.state.mu.TryLock() {
		return
	}
	defer sink.state.mu.Unlock()
	if len(sink.state.results) != 0 {
		sink.seen.Store(true)
	}
}

func checkFailedChildCapture(t *testing.T, ctx context.Context, s *Store, h *homes.Homes, root string, producer *WorkProducer, origin seam.OpaqueID, identity seam.WorkProducerIdentity, child, parent seam.ConversationCoordinate, release chan struct{}, resultCh <-chan captureFixtureResult) {
	t.Helper()
	st, stateErr := s.children()
	if stateErr != nil {
		close(release)
		<-resultCh
		t.Fatal(stateErr)
	}
	childJobMu.Lock()
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		st.mu.Lock()
		allocated := st.resultSeq > 0
		st.mu.Unlock()
		if allocated {
			break
		}
		if time.Now().After(deadline) {
			childJobMu.Unlock()
			<-resultCh
			t.Fatal("capture did not reach its blocked durable write")
		}
		runtime.Gosched()
	}
	page, pageErr := s.ReadPendingChildResults(ctx, producer, 0, 25)
	if pageErr != nil || len(page.Results) != 0 {
		childJobMu.Unlock()
		<-resultCh
		t.Fatalf("stalled capture became visible: %+v %v", page.Results, pageErr)
	}
	orphan := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 99, ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}}
	st.mu.Lock()
	st.results[orphan.ResultID] = orphan
	st.mu.Unlock()
	_, publishErr := s.PublishChildResult(ctx, producer, seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ResultID: orphan.ResultID, Parent: parent, ExpectedConfigRevision: 1})
	st.mu.Lock()
	_, progressed := st.progress[orphan.ResultID]
	_, published := st.published[orphan.ResultID]
	delete(st.results, orphan.ResultID)
	st.mu.Unlock()
	var publicationError seam.TypedError
	if !errors.As(publishErr, &publicationError) || publicationError.UnderlyingCause.Type != "child_publication_result_missing" || progressed || published {
		childJobMu.Unlock()
		<-resultCh
		t.Fatalf("unretained result started publication: progress=%v published=%v err=%v", progressed, published, publishErr)
	}
	path, pathErr := h.Files.Path("jobs/" + string(origin) + ".json")
	if pathErr == nil {
		pathErr = os.Rename(path, path+".fixture-hold")
	}
	childJobMu.Unlock()
	got := <-resultCh
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	if err := os.Rename(path+".fixture-hold", path); err != nil {
		t.Fatal(err)
	}
	if got.err == nil {
		t.Fatal("missing child job did not fail capture")
	}
	progressErr := s.saveChildPublicationProgress(ctx, st, origin, childPublicationProgress{Publication: seam.ChildResultPublication{ResultID: orphan.ResultID}})
	var progressError seam.TypedError
	if !errors.As(progressErr, &progressError) || progressError.UnderlyingCause.Type != "child_publication_result_missing" {
		t.Fatalf("unretained result wrote publication progress: %v", progressErr)
	}
	coldHomes, openErr := homes.Open(root, nil)
	if openErr != nil {
		t.Fatal(openErr)
	}
	job, _, readErr := coldHomes.Jobs.ReadRetained(string(origin))
	var cold childOriginRecord
	if readErr != nil || json.Unmarshal(job.Body, &cold) != nil || len(cold.Results) != 0 || len(cold.PublicationProgress) != 0 {
		t.Fatalf("failed capture left retained result or progress: %+v %v", cold, readErr)
	}

}
