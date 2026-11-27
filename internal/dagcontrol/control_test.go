package dagcontrol

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (l *eventLog) unitLines(kind string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var lines []string
	for _, line := range strings.Split(l.buf.String(), "\n") {
		if strings.Contains(line, `msg=unit.end`) && strings.Contains(line, "unit_kind="+kind+" ") {
			lines = append(lines, line)
		}
	}
	return lines
}

// One control ends in exactly one dag.control unit event carrying its ids,
// outcome, effect and typed cause; none of the old arrived / not recorded lines
// is written.
func TestControlEndsInOneUnitEvent(t *testing.T) {
	s, out, _ := eventService(t, nil)
	for _, c := range []seam.DAGTaskCommand{
		{CommandID: "cmd-retry", Action: seam.DAGActionRetry, RunID: "no-such-run", TaskID: "t1"},
		{CommandID: "cmd-cancel", Action: seam.DAGActionCancel, RunID: "no-such-run", TaskID: "t1"},
	} {
		if _, err := s.ControlDAG(context.Background(), c); err == nil {
			t.Fatalf("%s on a missing run succeeded", c.Action)
		}
	}
	lines := out.unitLines(unitDAGControl)
	if len(lines) != 2 {
		t.Fatalf("got %d dag.control events, want 2:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for i, id := range []string{"cmd-retry", "cmd-cancel"} {
		line := lines[i]
		for _, want := range []string{"command_id=" + id, "run_id=no-such-run", "effect_state=", "cause.code=", "trace_id="} {
			if !strings.Contains(line, want) {
				t.Fatalf("event %d lacks %q: %s", i, want, line)
			}
		}
		if !strings.Contains(line, "outcome=refused") && !strings.Contains(line, "outcome=failed") {
			t.Fatalf("event %d outcome: %s", i, line)
		}
	}
	if !strings.Contains(lines[1], "stage_ms.act_first=") || !strings.Contains(lines[1], "effect_state=none") {
		t.Fatalf("a cancel refused before acting stopped nothing: %s", lines[1])
	}
	out.mu.Lock()
	all := out.buf.String()
	out.mu.Unlock()
	for _, gone := range []string{"DAG control arrived", "DAG control not recorded", "DAG control refused before acting"} {
		if strings.Contains(all, gone) {
			t.Fatalf("replaced line %q still written", gone)
		}
	}
}

// A pass ends in one dag.pass unit event with what woke it and its counts.
func TestPassEndsInOneUnitEvent(t *testing.T) {
	_, out, _ := eventService(t, nil)
	lines := out.unitLines(unitDAGPass)
	if len(lines) == 0 {
		t.Fatal("no dag.pass event")
	}
	for _, want := range []string{"woken_by=catch_up", "outcome=completed", "effect_state=observed", "next=sweep_end", "stage_ms.scan="} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("pass event lacks %q: %s", want, lines[0])
		}
	}
}
