package dag

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func newPinnedCreateFixture(t *testing.T) (*homes.Homes, *runDoc) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	run := &runDoc{RunID: "new-run", Sequence: 7, Principal: "operator", Title: "fixture", State: "pending", CreatedAt: now(),
		Parent: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "head"},
		Tasks:  []*taskDoc{{ID: "task", Key: "first", State: "ready"}}}
	return h, run
}

func TestPinnedRunCreateRetainsExactIdentityAndIsOneShot(t *testing.T) {
	ctx := context.Background()
	h, run := newPinnedCreateFixture(t)
	attempt, err := preparePinnedRunCreate(ctx, h.Jobs, h.Jobs.RetainedStamp(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	run.Title, run.Tasks[0].Key = "changed later", "different"
	if attempt.next.Title != "fixture" || attempt.next.Sequence != 7 || attempt.next.Tasks[0].Key != "first" || attempt.prepared.Owner.ConversationID != "parent" {
		t.Fatal("caller mutation changed the frozen admission")
	}
	created, entered, err := writePinnedRunCreate(ctx, attempt)
	if err != nil || !created || !entered || !attempt.entered || attempt.notice == nil {
		t.Fatalf("pinned create: created=%v entered=%v err=%v", created, entered, err)
	}
	attempt.notice()
	attempt.notice = nil
	if created, entered, err = writePinnedRunCreate(ctx, attempt); err == nil || created || entered {
		t.Fatalf("same owner issued another create: %v %v %v", created, entered, err)
	}
	if ok, err := h.Jobs.ConfirmActiveReplacement(ctx, attempt.prepared); err != nil || !ok {
		t.Fatalf("sync exact admission: %v %v", ok, err)
	}
	release, err := attempt.pin.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	job, archived, err := h.Jobs.ReadRetained(string(attempt.next.RunID))
	if err != nil || archived || !reflect.DeepEqual(job, attempt.prepared) {
		t.Fatalf("saved admission changed: %+v %v", job, err)
	}
}

func TestPinnedRunCreateRejectsStaleInventoryAndCancelledCaller(t *testing.T) {
	ctx := context.Background()
	h, run := newPinnedCreateFixture(t)
	stamp := h.Jobs.RetainedStamp()
	attempt, err := preparePinnedRunCreate(ctx, h.Jobs, stamp, run)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	if err = h.Jobs.Write(jobfiles.Job{ID: "other", Kind: "synthetic", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	created, entered, err := writePinnedRunCreate(ctx, attempt)
	if !errors.Is(err, jobfiles.ErrRetainedChanged) || created || entered || attempt.entered || attempt.notice != nil {
		t.Fatalf("stale inventory entered writer: %v %v %v", created, entered, err)
	}
	if _, _, err = h.Jobs.ReadRetained(string(run.RunID)); !jobfiles.IsMissing(err) {
		t.Fatalf("unattempted creation changed files: %v", err)
	}
	other, err := preparePinnedRunCreate(ctx, h.Jobs, h.Jobs.RetainedStamp(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer other.pin.Close()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if created, entered, err = writePinnedRunCreate(cancelled, other); !errors.Is(err, context.Canceled) || created || entered || other.notice != nil {
		t.Fatalf("cancelled create entered writer: %v %v %v", created, entered, err)
	}
}

func TestPinnedRunCreateRejectsSameRootABA(t *testing.T) {
	ctx := context.Background()
	h, run := newPinnedCreateFixture(t)
	peer, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := preparePinnedRunCreate(ctx, h.Jobs, h.Jobs.RetainedStamp(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	created, entered, err := writePinnedRunCreate(ctx, attempt)
	if err != nil || !created || !entered {
		t.Fatalf("pinned create: %v %v %v", created, entered, err)
	}
	if attempt.notice != nil {
		attempt.notice()
		attempt.notice = nil
	}
	changed := attempt.prepared
	changed.Cause = "intervening peer writer"
	if err = peer.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	current, err := peer.Jobs.Read(string(run.RunID))
	if err != nil {
		t.Fatal(err)
	}
	matched, _, notice, err := peer.Jobs.ReplaceActiveIfUnchangedDeferred(ctx, current, attempt.prepared)
	if notice != nil {
		notice()
	}
	if err != nil || !matched {
		t.Fatalf("restore exact bytes: %v %v", matched, err)
	}
	if ok, err := h.Jobs.ConfirmActiveReplacement(ctx, attempt.prepared); err != nil || !ok {
		t.Fatalf("sync exact current bytes: %v %v", ok, err)
	}
	if release, err := attempt.pin.TryCommit(ctx); !errors.Is(err, jobfiles.ErrFinalizationChanged) || release != nil {
		if release != nil {
			release()
		}
		t.Fatalf("original pin accepted intervening ABA: %v", err)
	}
}

func TestPinnedRunCreateRejectsUnretainedCapability(t *testing.T) {
	h, run := newPinnedCreateFixture(t)
	run.Tasks[0].Attempts = []*attemptDoc{{ID: "attempt", AdmissionPending: &seam.ChildCreateCommand{OriginalAttachment: &seam.AttachmentCoordinate{AttachmentID: "live"}}}}
	if attempt, err := preparePinnedRunCreate(context.Background(), h.Jobs, h.Jobs.RetainedStamp(), run); err == nil || attempt != nil {
		if attempt != nil {
			attempt.pin.Close()
		}
		t.Fatalf("unretained capability was silently collapsed: %+v %v", attempt, err)
	}
}
