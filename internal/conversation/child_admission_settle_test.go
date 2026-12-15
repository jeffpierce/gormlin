package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failed admission of a child that never ran ends its assignment job, so a
// DAG retry (which waits for the child job to end) is not refused forever with
// retry_attempt_live. Every other admission decision keeps the job's state.
func TestFailedAdmissionSettlesOnlyAnUnstartedChild(t *testing.T) {
	admission := func(outcome seam.Outcome, seq int64) seam.ChildResultObservation {
		return seam.ChildResultObservation{ResultSequence: seq, Outcome: outcome, Source: seam.ChildResultSource{Kind: childSourceAdmission}}
	}
	provider := seam.ChildResultObservation{ResultSequence: 1, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceProvider}}
	priorAdmission := admission(seam.OutcomeFailed, 1)
	cases := []struct {
		name  string
		state string
		cause string
		prior []seam.ChildResultObservation
		obs   seam.ChildResultObservation
		live  bool
		want  string
	}{
		{"unstarted child, failed admission", jobfiles.StateRunning, "", nil, admission(seam.OutcomeFailed, 1), false, jobfiles.StateFailed},
		{"second failed admission", jobfiles.StateRunning, "", []seam.ChildResultObservation{priorAdmission}, admission(seam.OutcomeFailed, 2), false, jobfiles.StateFailed},
		{"invocation live", jobfiles.StateRunning, "", nil, admission(seam.OutcomeFailed, 1), true, jobfiles.StateRunning},
		{"child already ran", jobfiles.StateDone, "", []seam.ChildResultObservation{provider}, admission(seam.OutcomeFailed, 2), false, jobfiles.StateDone},
		{"ran and running again", jobfiles.StateRunning, "", []seam.ChildResultObservation{provider}, admission(seam.OutcomeFailed, 2), false, jobfiles.StateRunning},
		{"held admission", jobfiles.StateRunning, "", nil, admission(seam.OutcomeHeld, 1), false, jobfiles.StateRunning},
		{"stop cause recorded", jobfiles.StateRunning, "stop_requested", nil, admission(seam.OutcomeFailed, 1), false, jobfiles.StateRunning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			job := jobfiles.Job{ID: "origin", Kind: childJobKind, State: c.state, Cause: c.cause}
			rec := childOriginRecord{Results: c.prior}
			var latest *seam.ChildResultObservation
			if len(c.prior) != 0 {
				latest = &c.prior[len(c.prior)-1]
			}
			next, known, err := captureNextJob(job, rec, latest, c.obs, c.live)
			if err != nil {
				t.Fatal(err)
			}
			if !known {
				t.Fatal("an admission decision always leaves the job state known")
			}
			if next.State != c.want {
				t.Fatalf("state = %q, want %q", next.State, c.want)
			}
		})
	}
}

// A dispatch admitted after a failed admission settled the job still sets the
// job's state from its own result.
func TestResultAfterSettledAdmissionStillSetsState(t *testing.T) {
	failed := seam.ChildResultObservation{ResultSequence: 1, Outcome: seam.OutcomeFailed, Source: seam.ChildResultSource{Kind: childSourceAdmission}}
	job := jobfiles.Job{ID: "origin", Kind: childJobKind, State: jobfiles.StateFailed}
	rec := childOriginRecord{Results: []seam.ChildResultObservation{failed}}
	done := seam.ChildResultObservation{ResultSequence: 2, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceProvider}}
	next, known, err := captureNextJob(job, rec, &rec.Results[0], done, false)
	if err != nil {
		t.Fatal(err)
	}
	if !known || next.State != jobfiles.StateDone {
		t.Fatalf("state = %q known=%v, want done", next.State, known)
	}
}
