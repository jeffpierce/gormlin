package workexecution

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *recoveryRig) add(prefix string, n, kind int) {
	for i := 0; i < n; i++ {
		r.write(fmt.Sprintf("%s-%03d", prefix, i), kind)
	}
}

func (r *recoveryRig) publishedCounts() map[seam.OpaqueID]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[seam.OpaqueID]int{}
	for id, n := range r.published {
		out[id] = n
	}
	return out
}

// fire runs the recovery retry the executor armed, as the loop does when its timer is due, and returns the delay
// it had been armed for.
func (r *recoveryRig) fire() time.Duration {
	r.t.Helper()
	at := r.e.retry.next()
	if at.IsZero() {
		r.t.Fatal("no recovery retry is armed")
	}
	r.e.retry.mu.Lock()
	delay := r.e.retry.recovery.delay
	r.e.retry.mu.Unlock()
	r.e.retry.due(at)
	r.pass()
	return delay
}

func (r *recoveryRig) idleInfos() []logRec {
	var out []logRec
	for _, rec := range r.logs.find("job result recovery idle") {
		if rec.level == slog.LevelInfo {
			out = append(out, rec)
		}
	}
	return out
}

// finalHeldCount is final_held on the store's last DEBUG count line of a recovery pass that owed no read retry.
func (r *recoveryRig) finalHeldCount() int {
	lines := r.logs.find("job result recovery owes no read retry")
	if len(lines) == 0 {
		return -1
	}
	return asInt(lines[len(lines)-1].attrs["final_held"])
}

// A result that finished while its parent chat was archived waits with no timer and is delivered once, by the
// recovery pass the unarchive wake owes (executor_subscribe.go, WorkChangeUnarchive owes recovery).
func TestArchivedParentResultIsDeliveredOnceOnUnarchive(t *testing.T) {
	r := newRecoveryRig(t)
	r.add("plain", 20, plainJob)
	r.add("archived", 3, archivedJob)
	r.pass()
	if got := r.publishedCounts(); len(got) != 0 || !r.e.retry.next().IsZero() {
		t.Fatalf("while archived: published %v, timer armed %v; want nothing", got, !r.e.retry.next().IsZero())
	}
	r.mu.Lock()
	clear(r.archived) // the chats come back from the archive
	r.mu.Unlock()
	r.pass() // the recovery pass the unarchive owes
	r.pass() // another unarchive
	r.restart()
	r.pass() // and a restart
	got := r.publishedCounts()
	t.Logf("published after unarchive, a second unarchive and a restart: %v", got)
	if len(got) != 3 {
		t.Fatalf("delivered %d of 3 archived-parent results", len(got))
	}
	for id, n := range got {
		if n != 1 {
			t.Errorf("result %s delivered %d times, want once", id, n)
		}
	}
	if passes, read := r.idleHour(); passes != 0 || read != 0 {
		t.Errorf("after delivery: %d recovery passes read %d jobs in an idle hour", passes, read)
	}
}

// A parent read that fails for a transient reason (a transcript, or the parent status of a final hold) keeps the
// retry armed at its backoff; each retry is a full pass (Prime's ruling, 18:28 PT). Once the reads succeed the result
// is delivered once, recovery logs one idle INFO, and no timer is left.
func TestTransientParentReadIsRetriedAtBackoffThenIdle(t *testing.T) {
	r := newRecoveryRig(t)
	r.add("plain", 20, plainJob)
	r.add("final", 2, finalHeldJob)
	r.add("owed", 1, owedJob)
	r.failing["owed-000"] = 2
	r.statusErr["chat-final-000"] = 1000
	r.pass()
	if len(r.idleInfos()) != 0 {
		t.Fatal("recovery said idle while reads were failing")
	}
	first := r.fire() // the transcript fails again
	r.mu.Lock()
	r.statusErr["chat-final-000"] = 0
	r.mu.Unlock()
	second := r.fire() // both reads succeed: the result is queued and delivered
	t.Logf("retries fired after %v and %v; published %v", first, second, r.publishedCounts())
	if first != 2*time.Second || second != 4*time.Second {
		t.Errorf("retry delays %v, %v; want the 2s, 4s backoff", first, second)
	}
	if got := r.publishedCounts()["job-result-owed-000"]; got != 1 || len(r.publishedCounts()) != 1 {
		t.Errorf("published %v; want job-result-owed-000 once", r.publishedCounts())
	}
	if passes, read := r.idleHour(); passes != 0 || read != 0 {
		t.Errorf("after the retry cleared: %d recovery passes read %d jobs in an idle hour", passes, read)
	}
	if infos := r.idleInfos(); len(infos) != 1 || r.finalHeldCount() != 2 {
		t.Errorf("idle INFO lines %+v, final_held=%d; want one, with final_held=2", infos, r.finalHeldCount())
	}
}

// A result owed across a restart (an earlier run enrolled its wake, the parent transcript lacks it) is found by
// the boot catch-up, which examines every retained job once, and is delivered once.
func TestBootCatchUpDeliversAResultOwedAcrossARestart(t *testing.T) {
	r := newRecoveryRig(t)
	r.add("plain", 40, plainJob)
	r.add("delivered", 10, deliveredJob)
	r.add("owed", 1, owedJob)
	examined, _, _ := r.pass()
	r.restart()
	again, _, _ := r.pass()
	t.Logf("boot examined %d of 51; after a restart %d; published %v", examined, again, r.publishedCounts())
	if examined != 51 || again != 51 {
		t.Errorf("boot catch-up examined %d and %d of 51 retained jobs, want every one once per boot", examined, again)
	}
	if got := r.publishedCounts(); len(got) != 1 || got["job-result-owed-000"] != 1 {
		t.Errorf("published %v; want only job-result-owed-000, once", got)
	}
	if !r.e.retry.next().IsZero() {
		t.Error("the boot catch-up left a recovery timer armed")
	}
}

// Final holds stay held and listed for the operator, with no timer and never redelivered. One whose parent work
// ends leaves the held list on its next read (lazy settlement, Prime's ruling 18:31 PT): no event reaches recovery.
func TestFinalHoldsStayListedAndAnEndedParentSettlesOnTheNextRead(t *testing.T) {
	r := newRecoveryRig(t)
	r.add("plain", 10, plainJob)
	r.add("final", 3, finalHeldJob)
	r.pass()
	if passes, read := r.idleHour(); passes != 0 || read != 0 {
		t.Fatalf("final holds ran %d recovery passes reading %d jobs in an idle hour", passes, read)
	}
	ctx := context.Background()
	list, err := r.store.ListHeldJobResults(ctx, "principal", "machine")
	if err != nil || len(list.Results) != 3 {
		t.Fatalf("held list: %d results, err %v; want 3", len(list.Results), err)
	}
	r.mu.Lock()
	r.ended["chat-final-001"] = true
	r.mu.Unlock()
	list, err = r.store.ListHeldJobResults(ctx, "principal", "machine")
	if err != nil {
		t.Fatal(err)
	}
	var left []seam.OpaqueID
	for _, held := range list.Results {
		left = append(left, held.JobID)
		if held.HeldCause != "job_result_delivery_unknown" {
			t.Errorf("held %s: cause %q", held.JobID, held.HeldCause)
		}
	}
	t.Logf("held list after final-001's parent ended: %v; auto-dismiss receipts: %d", left, len(r.logs.find("job result auto-dismissed because parent work ended")))
	if len(left) != 2 || left[0] == "final-001" || left[1] == "final-001" {
		t.Errorf("held list %v; want final-000 and final-002", left)
	}
	if got := r.publishedCounts(); len(got) != 0 {
		t.Errorf("final holds were redelivered: %v", got)
	}
	if infos := r.idleInfos(); len(infos) != 1 || r.finalHeldCount() != 3 {
		t.Errorf("idle INFO lines %+v, final_held=%d; want one, with final_held=3", infos, r.finalHeldCount())
	}
}
