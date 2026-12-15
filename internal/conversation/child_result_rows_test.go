package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A child result whose row the job file holds twice is still delivered: its
// publication is saved and the parent's wake is activated. A later capture
// from the same child is saved too, and after a reload the job file and the
// books hold one row for the result, with the closeout marker an earlier copy
// carried.
func TestDuplicatedChildResultRowIsPublishedCapturedAndReloaded(t *testing.T) {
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
	entry := manifest.Entries[0]
	origin := entry.Admission.WorkOriginID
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
	page, err := s.ReadChildOutcomeSources(ctx, producer, origin, "", 25)
	if err != nil || len(page.Sources) != 1 {
		t.Fatalf("outcome sources: %+v %v", page, err)
	}
	obs, err := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ChildWorkOriginID: origin, Source: page.Sources[0].Source})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if err = s.updateChildJobBody(origin, func(r *childOriginRecord) { r.Results = append(r.Results, obs) }); err != nil {
		t.Fatal(err)
	}
	if rows := resultRows(t, h, origin, obs.ResultID); len(rows) != 2 {
		t.Fatalf("fixture holds %d rows of the result, want 2", len(rows))
	}
	pub, err := s.PublishChildResult(ctx, producer, seam.ChildResultPublishCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		ResultID: obs.ResultID, Parent: manifest.Parent, ExpectedConfigRevision: 1,
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", VendorModelID: "model",
			ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "credential-source", BillingLaneID: "lane"}})
	if err != nil || pub.ResultID != obs.ResultID {
		t.Fatalf("a result written twice was not published: %+v %v", pub, err)
	}
	f := s.flight()
	f.mu.Lock()
	_, woke := f.wakes[pub.Wake.WorkOriginID]
	f.mu.Unlock()
	if pub.Wake.WorkOriginID == "" || !woke {
		t.Fatalf("the parent wake %q was not activated", pub.Wake.WorkOriginID)
	}

	// An earlier copy carries the closeout marker; the last copy does not.
	closeout := seam.NewOpaqueID()
	if err = s.updateChildJobBody(origin, func(r *childOriginRecord) {
		for i := range r.Results {
			if r.Results[i].ResultID == obs.ResultID {
				unmarked := r.Results[i]
				r.Results[i].CloseoutRolloverCommandID = closeout
				r.Results = append(r.Results, unmarked)
				return
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	later := obs
	later.ResultID, later.ReceiptID, later.ResultSequence = seam.NewOpaqueID(), seam.NewOpaqueID(), obs.ResultSequence+1
	later.Source = seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}
	later.Outcome, later.Error, later.CreatedAt = seam.OutcomeCompleted, nil, time.Now().UTC()
	pendingRoot, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: later.Source}
	_, lease, err := s.captureResultInJob(ctx, pendingRoot, entry.Admission.Producer, command, later, hold)
	if err != nil {
		t.Fatalf("a later capture from the same child was refused: %v", err)
	}
	lease.finishDetached()

	reopenedHomes, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := resultRows(t, reopenedHomes, origin, obs.ResultID)
	if len(rows) != 1 || rows[0].CloseoutRolloverCommandID != closeout {
		t.Fatalf("job file holds %d rows of the result (%+v), want one with closeout %q", len(rows), rows, closeout)
	}
	if len(resultRows(t, reopenedHomes, origin, later.ResultID)) != 1 {
		t.Fatal("the later result is not in the job file")
	}
	// The child books are shared per data root in a process, so the reload is
	// the boot loader run into fresh books.
	st := &childState{origins: map[seam.OpaqueID]childOriginRecord{}, recoveredOrigins: map[seam.OpaqueID]childOriginRecord{}, results: map[seam.OpaqueID]seam.ChildResultObservation{},
		earlier: map[seam.OpaqueID]struct{}{}, published: map[seam.OpaqueID]seam.ChildResultPublication{}, progress: map[seam.OpaqueID]childPublicationProgress{},
		quiet: map[seam.OpaqueID]childQuietResult{}, bootOrigins: map[seam.OpaqueID]struct{}{}, stops: map[seam.OpaqueID]seam.ChildStopReceipt{}}
	if _, err = NewStore(reopenedHomes, nil).loadChildren(st); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	reloaded, found := st.results[obs.ResultID]
	st.mu.Unlock()
	if !found || reloaded.CloseoutRolloverCommandID != closeout {
		t.Fatalf("after reload the result's closeout = %q (found=%v), want %q", reloaded.CloseoutRolloverCommandID, found, closeout)
	}
}

func resultRows(t *testing.T, h *homes.Homes, origin, result seam.OpaqueID) []seam.ChildResultObservation {
	t.Helper()
	job, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	var rows []seam.ChildResultObservation
	for _, r := range rec.Results {
		if r.ResultID == result {
			rows = append(rows, r)
		}
	}
	return rows
}
