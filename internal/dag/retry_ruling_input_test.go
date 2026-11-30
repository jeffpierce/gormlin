package dag

import (
	"fmt"
	"strings"
	"testing"
)

func TestQueuedPlainRetryCarriesRulingIntoNextAttempt(t *testing.T) {
	f := newRetryFixture(t)
	const reason = "retry after adding coverage for empty input"
	cmd, queued := queueRetryForExecution(t, f, reason)
	key := QueuedRetryKey{RunID: f.run, TaskID: cmd.TaskID, CommandID: cmd.CommandID}
	if err := f.s.ExecuteQueuedRetry(f.ctx, key); err != nil {
		t.Fatal(err)
	}
	run, _, err := f.s.exactRun(f.run)
	if err != nil {
		t.Fatal(err)
	}
	attempt := run.currentAttempt(run.task(cmd.TaskID))
	if attempt == nil || len(attempt.InputContext) != 1 {
		t.Fatalf("retry input context = %+v", attempt)
	}
	want := fmt.Sprintf("Orchestrator ruling on this retry (ruled by %s at %s):\n%s", rulerLabel(queued.By.Actor), queued.QueuedAt, reason)
	if got := attempt.InputContext[0]; got.Kind != "orchestrator_retry_ruling" || got.Text != want || got.Bytes != len(want) {
		t.Fatalf("retry ruling context = %+v, want %q", got, want)
	}
	logs := f.logs.String()
	if !strings.Contains(logs, "kind=orchestrator_retry_ruling") || strings.Contains(logs, reason) {
		t.Fatalf("retry ruling receipt missing or exposed text: %s", logs)
	}
}
