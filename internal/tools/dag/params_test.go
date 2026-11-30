package dag

import "testing"

// A ruling on a review hold carries its reason in text; the host requires it
// from the run's parent agent, so the tool must pass it through.
func TestReviewRulingAcceptsReasonText(t *testing.T) {
	for _, action := range []string{"accept_anyway", "retry_at", "cancel_task"} {
		raw := `{"action":"` + action + `","run_id":"r","task_id":"t","expected_attempt_id":"a","text":"fixed and verified"`
		if action == "retry_at" {
			raw += `,"retry_choice":"pinned"`
		}
		p, err := decode([]byte(raw + `}`))
		if err != nil || p.Text != "fixed and verified" {
			t.Fatalf("%s with text: %+v %v", action, p, err)
		}
	}
}

func TestReview398RetryAcceptsText(t *testing.T) {
	p, err := decode([]byte(`{"action":"retry","run_id":"r","task_id":"t","text":"resume with the boundary case"}`))
	if err != nil || p.Text != "resume with the boundary case" {
		t.Fatalf("retry ruling text: %+v %v", p, err)
	}
}

func TestTaskNoteRequiresTaskAndText(t *testing.T) {
	p, err := decode([]byte(`{"action":"task_note","run_id":"r","task_id":"t","text":"fix this"}`))
	if err != nil || p.Text != "fix this" {
		t.Fatalf("task_note: %+v %v", p, err)
	}
	if _, err = decode([]byte(`{"action":"task_note","run_id":"r","task_id":"t"}`)); err == nil {
		t.Fatal("empty task note accepted")
	}
}
