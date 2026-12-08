package conversation

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// busyConversation appends turns to its own conversation, as other agents do while a child's result is read,
// and holds its second append inside the transcript fsync, with that conversation's state lock taken, until
// release is called: held closes once that append is in flight, so a read made before release is certain to
// overlap an unrelated write instead of hoping the scheduler runs one. stop releases the hold, ends the writer
// and reports its error.
func busyConversation(t *testing.T, ctx context.Context, s *Store, writes *atomic.Uint64) (stop func() error, held <-chan struct{}, release func()) {
	t.Helper()
	other, err := createRootWithTitleSource(ctx, "agent", "Busy", "manual")
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := s.transcriptFiles.path(string(other.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	inSync, released := make(chan struct{}), make(chan struct{})
	var holdOnce, releaseOnce sync.Once
	release = func() { releaseOnce.Do(func() { close(released) }) }
	previous := transcriptFileSync // replaced before the writer starts and restored after it ends
	transcriptFileSync = func(file *os.File) error {
		if file.Name() == path && writes.Load() >= 1 {
			holdOnce.Do(func() {
				close(inSync)
				<-released
			})
		}
		return previous(file)
	}
	quit, done := make(chan struct{}), make(chan error, 1)
	go func() {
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
			writes.Add(1)
		}
	}()
	var stopOnce sync.Once
	var stopErr error
	stop = func() error {
		stopOnce.Do(func() {
			release()
			close(quit)
			stopErr = <-done
			transcriptFileSync = previous
		})
		return stopErr
	}
	t.Cleanup(func() { _ = stop() })
	return stop, inSync, release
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
	d := appendRefusedRedispatch(t, ctx, s, manifest)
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
	var writes atomic.Uint64
	stop, held, release := busyConversation(t, ctx, s, &writes)
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the other conversation's second write did not reach its fsync")
	}
	before := writes.Load()
	opens := workReplayOpens.Load()
	start := time.Now()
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
	during := writes.Load()
	release()
	if stopErr := stop(); stopErr != nil {
		t.Fatal(stopErr)
	}
	if err != nil || pub.ResultID != obs.ResultID {
		t.Fatalf("publication while others write: %+v %v", pub, err)
	}
	if during != before {
		t.Fatalf("%d writes of the other conversation finished while one was held in its fsync", during-before)
	}
	if after := writes.Load(); after == before {
		t.Fatal("the other conversation's held write did not land once released")
	}
	t.Logf("outcome read %v, %d transcripts opened; read, capture and publication finished while another conversation's write was held in its fsync", readTook, opened)
}

// The worker list loads while worker jobs and transcripts are being written.
//
// Whether a job write lands inside a given read depends on how long writes
// take: on a Windows runner two writes landed in the whole 0.14 s that a
// fixed 20 reads took, both between reads. So the test reads at least
// rosterChurnMinReads times and keeps reading until one read has overlapped
// a write, failing only if none has by a generous deadline.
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
	changedDuring, reads := 0, 0
	deadline := time.Now().Add(rosterChurnDeadline)
	for ; reads < rosterChurnMinReads || changedDuring == 0; reads++ {
		if time.Now().After(deadline) {
			break
		}
		i := reads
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
		t.Fatalf("no job write landed during any of %d roster reads in %v; the case was not exercised", reads, rosterChurnDeadline)
	}
	t.Logf("%d roster reads, %d of them while jobs were written", reads, changedDuring)
}

const (
	rosterChurnMinReads = 20
	rosterChurnDeadline = 30 * time.Second
)
