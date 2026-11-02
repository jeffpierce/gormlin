package standingagent

import (
	"reflect"
	"testing"
)

func TestRewriteRetiredTools(t *testing.T) {
	got, changes := RewriteRetiredTools([]string{"fs", "web_fetch", "goals.read", "jobs.goal_read", "bogus", "dag_hold", "*"})
	want := []string{"fs", "browser.fetch_page", "jobs.goal_read", "bogus", "dag.task_hold", "*"}
	if !reflect.DeepEqual(got, want) || len(changes) != 3 {
		t.Fatalf("got %v, %d changes", got, len(changes))
	}
	if again, c := RewriteRetiredTools(got); len(c) != 0 || !reflect.DeepEqual(again, got) {
		t.Fatalf("second pass changed %v", again)
	}
}
