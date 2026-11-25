package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The first start after a process ended settles that process's children once:
// finished children whose results reached their parent are left as they are;
// one running at the stop and one whose result was captured but never sent are
// written settled, the running one with its interrupted outcome. Nothing is
// sent to the parent. A second start settles nothing, writes nothing and logs
// no line per child: one receipt with the counts.
func TestStartSettlesEarlierChildrenOnce(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	out := &lockedBuffer{}
	p.log = slog.New(slog.NewTextHandler(out, nil))
	run := p.producerIdentity(seam.DAGRunWorkProducerKind, "run-finished")
	turn := p.producerIdentity(MessageWorkProducerKind, "parent-turn")
	finished := []restartChild{p.admitChild(t, ctx, run, "1 contract", true), p.admitChild(t, ctx, run, "2 review", true), p.admitChild(t, ctx, turn, "subagent", true)}
	rolled := p.admitChild(t, ctx, run, "3 handoff", true)
	running := p.admitChild(t, ctx, run, "4 still working", false)
	owed := p.admitChild(t, ctx, turn, "5 answered, never sent", true)

	p.restart(t, false) // the process in which the children ran
	for i := range finished {
		p.deliver(t, ctx, &finished[i])
	}
	p.deliver(t, ctx, &rolled)
	markCloseout(t, p, rolled)
	p.capture(t, ctx, &owed)
	parentBytes, parentInbox := p.parentEvidence(t)
	jobBefore := p.jobFile(t, finished[0].admission.WorkOriginID)

	p.restart(t, true)
	mark := out.mark()
	got, err := p.s.SettleChildrenAtStart(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first start: %+v", got)
	if got.Examined != 6 || got.AlreadySettled[RestartSettledPublication] != 4 || got.SettledNow[RestartLeftUnfinished] != 1 ||
		got.SettledNow[RestartLeftDeliveryOwed] != 1 || got.ResultsFound != 1 || got.Interrupted != 1 || got.Unsaved != 0 {
		t.Fatalf("first start: %+v", got)
	}
	if lines := logLines(out, mark, "conversation.child.settled_at_start"); len(lines) != 2 {
		t.Fatalf("first start logged %d settlements, want 2: %q", len(lines), lines)
	}
	if receipt := logLines(out, mark, "conversation.child.start_settlement"); len(receipt) != 1 || !strings.Contains(receipt[0], "settled_now=2") || !strings.Contains(receipt[0], "already_settled=4") {
		t.Fatalf("first start receipt: %q", receipt)
	}
	if !bytes.Equal(p.jobFile(t, finished[0].admission.WorkOriginID), jobBefore) {
		t.Fatal("the start rewrote a finished child")
	}
	if b, inbox := p.parentEvidence(t); b != parentBytes || inbox != parentInbox {
		t.Fatalf("the parent received something: transcript %d -> %d bytes, inbox %d -> %d", parentBytes, b, parentInbox, inbox)
	}
	rec, job := p.childRecord(t, running.admission.WorkOriginID)
	if rec.RestartSettled == nil || rec.RestartSettled.Cause != RestartLeftUnfinished || job.State != jobfiles.StateInterrupted ||
		len(rec.Results) != 1 || rec.Results[0].Source.Kind != childSourceRestart || rec.Results[0].Outcome != seam.OutcomeInterrupted {
		t.Fatalf("running child: %s %+v %+v", job.State, rec.RestartSettled, rec.Results)
	}
	rec, job = p.childRecord(t, owed.admission.WorkOriginID)
	if rec.RestartSettled == nil || rec.RestartSettled.Cause != RestartLeftDeliveryOwed || len(rec.RestartSettled.Available) != 1 ||
		rec.RestartSettled.Available[0] != owed.resultID || job.State != jobfiles.StateDone {
		t.Fatalf("unsent child: %s %+v", job.State, rec.RestartSettled)
	}
	if !p.s.ChildResultSettled(owed.resultID) || p.s.ChildOriginWaiting(owed.admission.WorkOriginID) != 0 {
		t.Fatal("the unsent result is still owed to its parent")
	}
	rows := p.roster(t, ctx)
	for origin, row := range rows {
		if row.Error != nil {
			t.Fatalf("worker %s shows an error: %+v", origin, row.Error)
		}
	}
	if rows[running.admission.WorkOriginID].State != seam.WorkerRosterInterrupted || rows[owed.admission.WorkOriginID].State != seam.WorkerRosterCompleted {
		t.Fatalf("roster: running %q, unsent %q", rows[running.admission.WorkOriginID].State, rows[owed.admission.WorkOriginID].State)
	}

	p.restart(t, true)
	before := map[seam.OpaqueID][]byte{}
	for _, c := range append(append([]restartChild{}, finished...), rolled, running, owed) {
		before[c.admission.WorkOriginID] = p.jobFile(t, c.admission.WorkOriginID)
	}
	mark = out.mark()
	if got, err = p.s.SettleChildrenAtStart(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("second start: %+v", got)
	if countTotal(got.SettledNow) != 0 || got.AlreadySettled[RestartSettledAtStart] != 2 || got.AlreadySettled[RestartSettledPublication] != 4 || got.Interrupted != 0 {
		t.Fatalf("second start: %+v", got)
	}
	if lines := logLines(out, mark, "conversation.child."); len(lines) != 1 || !strings.Contains(lines[0], "conversation.child.start_settlement") {
		t.Fatalf("second start logged more than its receipt: %q", lines)
	}
	for origin, raw := range before {
		if !bytes.Equal(p.jobFile(t, origin), raw) {
			t.Fatalf("the second start rewrote child %s", origin)
		}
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
	got, err := p.s.SettleChildrenAtStart(ctx)
	if err != nil || got.AlreadySettled[RestartSettledAfterStop] != 1 || countTotal(got.SettledNow) != 0 {
		t.Fatalf("start: %+v %v", got, err)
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
	raw, err := os.ReadFile(filepath.Join(p.root, "jobs", "child", string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (p *restartProfile) childRecord(t *testing.T, origin seam.OpaqueID) (childOriginRecord, jobfiles.Job) {
	t.Helper()
	job, err := p.h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	return rec, job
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

// logLines are the log lines written after mark that contain key.
func logLines(b *lockedBuffer, mark int, key string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, line := range strings.Split(b.buf.String()[mark:], "\n") {
		if strings.Contains(line, key) {
			out = append(out, line)
		}
	}
	return out
}
