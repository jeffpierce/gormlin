package conversation

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// busyConversation appends turns to its own conversation until stop closes,
// as other agents do while a child's result is read. started closes after the
// first append; the returned func waits for it to finish and reports its error.
func busyConversation(t *testing.T, ctx context.Context, s *Store) (stop func() error, started <-chan struct{}) {
	t.Helper()
	other, err := createRootWithTitleSource(ctx, "agent", "Busy", "manual")
	if err != nil {
		t.Fatal(err)
	}
	quit, done, first := make(chan struct{}), make(chan error, 1), make(chan struct{})
	go func() {
		var once sync.Once
		for generation := int64(1 << 30); ; generation++ {
			select {
			case <-quit:
				done <- nil
				return
			default:
			}
			if err := appendParentTurn(ctx, s, other.ConversationID, generation); err != nil {
				done <- err
				return
			}
			once.Do(func() { close(first) })
		}
	}()
	return func() error { close(quit); return <-done }, first
}

// An enrolled child's outcome is read, captured and published while another
// conversation is written continuously, and the read opens no transcript, so
// its cost does not grow with unrelated history.
func TestChildOutcomeDeliveredWhileOthersWrite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	manifest := writeColdWorkFixture(t, ctx, s)
	appendHistory(t, ctx, s, manifest.Parent.ConversationID, 20<<20)
	entry := manifest.Entries[0]
	origin := entry.Admission.WorkOriginID
	// The decision is recorded the way a dispatch of this process records it:
	// in its transcript and in the process's work state.
	d := appendRestartDecision(t, ctx, s, manifest)
	work.mu.Lock()
	work.decisions[workDecisionKey{origin, d.Command.CommandID}] = d
	work.decided[d.Command.CommandID] = origin
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.decisions, workDecisionKey{origin, d.Command.CommandID})
		delete(work.decided, d.Command.CommandID)
		work.mu.Unlock()
	})
	producer, err := s.NewWorkProducer(ctx, entry.Admission.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, scanErr := s.scanRetainedWorkDecisions(ctx, origin, producer.identity, "", 100)
	t.Logf("the whole-history decision scan the read used to make: %v on a quiet home (err=%v)", time.Since(start), scanErr)
	stop, started := busyConversation(t, ctx, s)
	<-started
	before, _ := transcriptEpochSnapshot(files)
	if _, _, scanErr = s.scanRetainedWorkDecisions(ctx, origin, producer.identity, "", 100); scanErr != nil {
		t.Logf("the same scan while another conversation is written: %v", scanErr)
	}
	opens := workReplayOpens.Load()
	start = time.Now()
	page, err := s.ReadChildOutcomeSources(ctx, producer, origin, "", 25)
	readTook, opened := time.Since(start), workReplayOpens.Load()-opens
	if err != nil || len(page.Sources) != 1 || page.Sources[0].Source.Kind != childSourceAdmission || page.Sources[0].Source.ReceiptID != d.ReceiptID {
		t.Fatalf("outcome read while others write: %+v %v", page, err)
	}
	if opened != 0 {
		t.Fatalf("the outcome read opened %d transcripts; it must not read retained history", opened)
	}
	obs, err := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: origin, Source: page.Sources[0].Source})
	if err != nil {
		t.Fatalf("capture while others write: %v", err)
	}
	pub, err := s.PublishChildResult(ctx, producer, seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ResultID: obs.ResultID, Parent: manifest.Parent, ExpectedConfigRevision: 1,
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", VendorModelID: "model",
			ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "credential-source", BillingLaneID: "lane"}})
	after, _ := transcriptEpochSnapshot(files)
	if stopErr := stop(); stopErr != nil {
		t.Fatal(stopErr)
	}
	if err != nil || pub.ResultID != obs.ResultID {
		t.Fatalf("publication while others write: %+v %v", pub, err)
	}
	if after == before {
		t.Fatal("no write landed while the outcome was read and delivered; the case was not exercised")
	}
	t.Logf("outcome read %v, %d transcripts opened; %d transcript mutations landed during read and delivery", readTook, opened, after-before)
}

// The worker list loads while worker jobs and transcripts are being written.
func TestWorkerRosterReadsWhileJobsChange(t *testing.T) {
	ctx := context.Background()
	s, h := rosterPrincipalFixture(t, []seam.WorkProducerIdentity{rosterOwner("p", "a", "parent-a"), rosterOwner("p", "b", "parent-b"), rosterOwner("p", "c", "parent-c")})
	quit, done, first := make(chan struct{}), make(chan error, 1), make(chan struct{})
	go func() {
		var once sync.Once
		for i := 0; ; i++ {
			select {
			case <-quit:
				done <- nil
				return
			default:
			}
			job := jobfiles.Job{ID: "busy-command", Kind: "command", State: jobfiles.StateRunning, Title: string(rune('a' + i%26))}
			if err := h.Jobs.Write(job); err != nil {
				done <- err
				return
			}
			once.Do(func() { close(first) })
		}
	}()
	<-first
	changedDuring := 0
	for i := 0; i < 20; i++ {
		before := h.Jobs.RetainedStamp()
		page, err := s.ReadWorkerRoster(ctx, "p", "", "", 10)
		if h.Jobs.RetainedStamp() != before {
			changedDuring++
		}
		if err != nil || len(page.Rows) != 3 {
			close(quit)
			<-done
			t.Fatalf("roster read %d while jobs change: %d rows, %v", i, len(page.Rows), err)
		}
	}
	close(quit)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if changedDuring == 0 {
		t.Fatal("no job write landed during a roster read; the case was not exercised")
	}
	t.Logf("20 roster reads, %d of them while jobs were written", changedDuring)
}
