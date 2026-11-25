package conversation

import (
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A caller answered "loading" is counted so the finishing read pushes; the next read of that page gets the finished
// result at once instead of starting the slow read again; a read that ended before the answer is returned as it is.
func TestRosterFlightLoadingThenSettled(t *testing.T) {
	var r rosterFlights
	starts := 0
	f, settled := r.join("k", time.Now().Add(-4*time.Second), func(*rosterFlight) { starts++ })
	if settled != nil || starts != 1 {
		t.Fatalf("first join: settled=%v starts=%d", settled, starts)
	}
	if again, _ := r.join("k", time.Now(), func(*rosterFlight) { starts++ }); again != f || starts != 1 {
		t.Fatalf("a second caller must share the read in progress (starts=%d)", starts)
	}
	page, had, _, finished := r.answerLoading("k", f)
	if finished || had || !page.Loading || !page.Available || page.LoadingNote == "" || page.Rows == nil || len(page.Rows) != 0 {
		t.Fatalf("loading answer = %+v had=%v finished=%v", page, had, finished)
	}
	done := seam.WorkerRosterPage{Rows: []seam.WorkerRosterRow{{WorkOriginID: "w1"}}, Available: true}
	if told := r.finish("k", f, done, nil); told != 1 {
		t.Fatalf("finish reported %d callers told loading, want 1", told)
	}
	got, settled := r.join("k", time.Now(), func(*rosterFlight) { starts++ })
	if got != nil || settled == nil || len(settled.page.Rows) != 1 || starts != 1 {
		t.Fatalf("the push-triggered read must be answered from the finished read: got=%v settled=%v starts=%d", got, settled, starts)
	}
	if _, settled = r.join("k", time.Now().Add(rosterSettledFor+time.Second), func(*rosterFlight) { starts++ }); settled != nil || starts != 2 {
		t.Fatalf("a settled result must expire (starts=%d)", starts)
	}
}

func TestRosterFlightFinishedBeforeAnswerIsNotLoading(t *testing.T) {
	var r rosterFlights
	f, _ := r.join("k", time.Now(), func(*rosterFlight) {})
	boom := errors.New("boom")
	if told := r.finish("k", f, seam.WorkerRosterPage{}, boom); told != 0 {
		t.Fatalf("told = %d", told)
	}
	if _, _, err, finished := r.answerLoading("k", f); !finished || !errors.Is(err, boom) {
		t.Fatalf("a read that ended before the answer must return its own result: finished=%v err=%v", finished, err)
	}
}

func TestRosterFlightFailureAfterLoadingKeepsEarlierRows(t *testing.T) {
	var r rosterFlights
	first, _ := r.join("k", time.Now(), func(*rosterFlight) {})
	r.finish("k", first, seam.WorkerRosterPage{Rows: []seam.WorkerRosterRow{{WorkOriginID: "w1"}}, Available: true}, nil)
	second, _ := r.join("k", time.Now().Add(time.Minute), func(*rosterFlight) {})
	page, had, _, _ := r.answerLoading("k", second)
	if !had || len(page.Rows) != 1 || !page.Loading {
		t.Fatalf("loading answer should carry the earlier read's rows: %+v had=%v", page, had)
	}
	boom := errors.New("boom")
	if told := r.finish("k", second, seam.WorkerRosterPage{}, boom); told != 1 {
		t.Fatalf("told = %d", told)
	}
	_, settled := r.join("k", time.Now(), func(*rosterFlight) { t.Fatal("a failed slow read must not restart at once") })
	if settled == nil || !errors.Is(settled.err, boom) || len(settled.page.Rows) != 1 {
		t.Fatalf("settled = %+v", settled)
	}
}
