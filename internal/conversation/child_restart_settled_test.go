package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Jobs run and a subagent that finished, and whose results were published
// to their parent, are not restart work: the start-up scan settles them from
// their own job files, the roster shows them ended, Stop leaves them alone,
// and nothing reaches the parent. A worker still running at the stop, and one
// whose newest result handed off to a rollover successor, stay candidates.
func TestFinishedChildrenAreNotRestartCandidates(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	run := p.producerIdentity(seam.DAGRunWorkProducerKind, "run-finished")
	turn := p.producerIdentity(MessageWorkProducerKind, "parent-turn")
	finished := []restartChild{p.admitChild(t, ctx, run, "1 contract", true), p.admitChild(t, ctx, run, "2 review", true), p.admitChild(t, ctx, turn, "subagent", true)}
	rolled := p.admitChild(t, ctx, run, "3 handoff", true)
	running := p.admitChild(t, ctx, run, "4 still working", false)

	p.restart(t, false) // the process in which the children finished
	for i := range finished {
		p.deliver(t, ctx, &finished[i])
	}
	p.deliver(t, ctx, &rolled)
	markCloseout(t, p, rolled)
	parentBytes, parentInbox := p.parentEvidence(t)
	jobBefore := p.jobFile(t, finished[0].admission.WorkOriginID)

	p.restart(t, true)
	scan, err := p.s.ScanRestartChildren(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("examined=%d settled=%v leftover=%v candidates=%d", scan.Examined, scan.Settled, scan.Leftover, len(scan.Candidates))
	if scan.Examined != 5 || scan.Settled[RestartSettledPublication] != 3 || scan.Leftover[RestartLeftUnfinished] != 1 || scan.Leftover[RestartLeftRollover] != 1 {
		t.Fatalf("scan: %+v", scan)
	}
	for _, c := range scan.Candidates {
		if c.Origin != running.admission.WorkOriginID && c.Origin != rolled.admission.WorkOriginID {
			t.Fatalf("a finished child is a restart candidate: %s", c.Origin)
		}
	}
	if len(scan.Candidates) == 0 {
		t.Fatal("the child still running at the stop is not a candidate")
	}
	// The classification of a settled publication from an earlier process is
	// delivered, never a review that republishes to the parent.
	c, err := p.s.ClassifyRestartCandidate(ctx, ChildRestartCandidate{Origin: finished[0].admission.WorkOriginID, ResultID: finished[0].resultID})
	if err != nil || c.Case != RestartDelivered {
		t.Fatalf("settled publication classified %q: %v", c.Case, err)
	}

	rows := p.roster(t, ctx)
	for _, f := range finished {
		row := rows[f.admission.WorkOriginID]
		if row.State != seam.WorkerRosterCompleted || row.FinishedAt == nil {
			t.Fatalf("finished child shown as %q (%s)", row.State, row.Reason)
		}
	}
	if row := rows[running.admission.WorkOriginID]; row.State != seam.WorkerRosterInterrupted {
		t.Fatalf("child running at the stop shown as %q", row.State)
	}

	reply, err := p.s.StopChildForOperator(ctx, "restart-principal", finished[0].admission.WorkOriginID)
	if err != nil || reply.Disposition != "already_finished" || reply.Stop != nil {
		t.Fatalf("stop of a finished child: %+v %v", reply, err)
	}
	if after := p.jobFile(t, finished[0].admission.WorkOriginID); !bytes.Equal(after, jobBefore) {
		t.Fatal("stop rewrote a finished child's record")
	}
	if rows = p.roster(t, ctx); rows[finished[0].admission.WorkOriginID].State != seam.WorkerRosterCompleted {
		t.Fatalf("finished child after stop shown as %q", rows[finished[0].admission.WorkOriginID].State)
	}
	if b, inbox := p.parentEvidence(t); b != parentBytes || inbox != parentInbox {
		t.Fatalf("the parent received something: transcript %d -> %d bytes, inbox %d -> %d", parentBytes, b, parentInbox, inbox)
	}
}

// A finished child whose job a Stop of a later start rewrote as cancelled is
// settled from its results; the rewritten state is what the roster shows.
func TestChildStoppedAfterItsResultIsSettled(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	child := p.admitChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run-stopped"), "1 contract", true)
	p.restart(t, false)
	p.deliver(t, ctx, &child)
	job, err := p.h.Jobs.Read(string(child.admission.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateCancelled, "stopped before provider admission"
	if err = p.h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	p.restart(t, true)
	scan, err := p.s.ScanRestartChildren(ctx)
	if err != nil || scan.Settled[RestartSettledAfterStop] != 1 || len(scan.Candidates) != 0 {
		t.Fatalf("scan: %+v %v", scan, err)
	}
	if row := p.roster(t, ctx)[child.admission.WorkOriginID]; row.State != seam.WorkerRosterCancelled || row.FinishedAt == nil {
		t.Fatalf("rewritten child shown as %q", row.State)
	}
	before := p.jobFile(t, child.admission.WorkOriginID)
	if reply, err := p.s.StopChildForOperator(ctx, "restart-principal", child.admission.WorkOriginID); err != nil || reply.Disposition != "already_finished" {
		t.Fatalf("stop: %+v %v", reply, err)
	}
	if !bytes.Equal(p.jobFile(t, child.admission.WorkOriginID), before) {
		t.Fatal("stop rewrote the record")
	}
}

// markCloseout records on the child's captured result that it closed out a
// context rollover, as a handoff to a successor does.
func markCloseout(t *testing.T, p *restartProfile, c restartChild) {
	t.Helper()
	job, err := p.h.Jobs.Read(string(c.admission.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil || len(rec.Results) != 1 {
		t.Fatalf("closeout fixture: %v", err)
	}
	rec.Results[0].CloseoutRolloverCommandID = seam.NewOpaqueID()
	if job.Body, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err = p.h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
}

func (p *restartProfile) jobFile(t *testing.T, origin seam.OpaqueID) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.root, "jobs", string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// parentEvidence is the parent transcript's size and its inbox items in this
// process: what any delivery to the parent would change.
func (p *restartProfile) parentEvidence(t *testing.T) (int64, int) {
	t.Helper()
	path, _, err := p.s.transcriptFiles.path(string(p.parent.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	f := p.s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	items := 0
	for _, r := range f.inbox {
		if r.item.ConversationID == p.parent.ConversationID {
			items++
		}
	}
	return info.Size(), items
}

// roster reads the worker list with every saved producer still open, as a
// Jobs run's producer is while its run exists.
func (p *restartProfile) roster(t *testing.T, ctx context.Context) map[seam.OpaqueID]seam.WorkerRosterRow {
	t.Helper()
	p.s.SetWorkerRosterProducerOpener(func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*WorkProducer, error) {
		return p.s.NewWorkProducer(lifetime, wanted, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	})
	page, err := p.s.ReadWorkerRoster(ctx, "restart-principal", "", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[seam.OpaqueID]seam.WorkerRosterRow{}
	for _, row := range page.Rows {
		if row.State == seam.WorkerRosterAdmitted {
			t.Fatalf("a child of an earlier run is shown waiting for its first run: %s", row.WorkOriginID)
		}
		rows[row.WorkOriginID] = row
	}
	return rows
}
