//go:build windows

package conversation

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// holdJobFile keeps the child's job file open without delete sharing, so the
// replacement rename of that file fails the way an antivirus scan or an indexer
// holding it does. The returned func lets go.
func holdJobFile(t *testing.T, p *restartProfile, origin seam.OpaqueID) func() {
	t.Helper()
	path, err := p.h.Files.Path("jobs/child/" + string(origin) + ".json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			f.Close()
		}
	}
	t.Cleanup(release)
	return release
}

// A capture whose job-file write failed is a failed capture: the caller gets
// the write's cause, nothing is readable or publishable from memory, and the
// same capture after the file is free saves exactly one result.
func TestChildCaptureReturnsItsJobWriteFailure(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	logs := &recordedLog{}
	p.log = slog.New(logs)
	p.restart(t, false)
	c := p.admitChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run-write-failure"), "worker", true)
	origin := c.admission.WorkOriginID
	release := holdJobFile(t, p, origin)

	producer := p.producer(t, ctx, c.admission.Producer)
	source := seam.ChildResultSource{Kind: childSourceProvider, OperationID: c.accepted.OperationID, ReceiptID: c.accepted.ReceiptID}
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: source}
	obs, err := p.s.CaptureChildResult(ctx, producer, command)
	if err == nil {
		t.Fatalf("capture succeeded although its job file write failed: %+v", obs)
	}
	if !strings.Contains(err.Error(), "save child result") {
		t.Fatalf("the failure does not name the write: %v", err)
	}
	if rec, _ := savedChildResults(t, p, origin); len(rec.Results) != 0 {
		t.Fatalf("the failed write reached the file (%d results); the failure was not injected", len(rec.Results))
	}
	if line, ok := logs.find("conversation.child.result_record_failed"); !ok || line["cause"] == "" {
		t.Fatalf("no ERROR naming the failed write: %v %v", line, ok)
	}
	if err = checkPendingChildCaptureOrigin(mustRoot(t, p), origin); err != nil {
		t.Fatalf("the failed write left the capture pending: %v", err)
	}
	if page, err := p.s.ReadPendingChildResults(ctx, producer, 0, 25); err != nil || len(page.Results) != 0 {
		t.Fatalf("a result the job file does not hold is readable: %+v %v", page, err)
	}
	release()

	obs, err = p.s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: source})
	if err != nil || obs.ResultID == "" {
		t.Fatalf("capture after the file was free: %+v %v", obs, err)
	}
	if rec, state := savedChildResults(t, p, origin); len(rec.Results) != 1 || rec.Results[0].ResultID != obs.ResultID || state == jobfiles.StateRunning {
		t.Fatalf("job file holds %d results in state %s, want exactly the captured one with its state", len(rec.Results), state)
	}
	if _, err = p.s.PublishChildResult(ctx, producer, seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ResultID: obs.ResultID, Parent: p.parent, ExpectedConfigRevision: 1, Binding: restartFixtureBinding}); err != nil {
		t.Fatalf("publish after a saved capture: %v", err)
	}
}
func mustRoot(t *testing.T, p *restartProfile) string {
	t.Helper()
	root, err := p.s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}
