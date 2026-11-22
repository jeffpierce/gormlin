//go:build windows

package jobprocess

import (
	"context"
	"testing"
	"time"
)

// The "root" fixture exits 0 while a descendant keeps running in the job.
func TestRootExitNoticeNamesSurvivingDescendant(t *testing.T) {
	root := startJobListFixture(t, NewWithLogger(nil), context.Background(), jobListHelperSpec(t, "root"), nil)
	if _, ok := root.RootExitNotice(); ok {
		// Possible only if the fixture root already exited; the fact is still valid.
		t.Log("root had already exited at first look")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		notice, ok := root.RootExitNotice()
		if ok {
			if notice.RootExitCode != 0 || notice.DescendantCount < 1 || len(notice.Descendants) < 1 || notice.Descendants[0].PID == 0 || notice.RootExitedAt.IsZero() {
				t.Fatalf("bad notice: %+v", notice)
			}
			t.Logf("root_exit_code=%d descendants=%+v", notice.RootExitCode, notice.Descendants)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no root-exit notice with a live descendant")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := root.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitJobListFixture(t, root)
	if _, ok := root.RootExitNotice(); ok {
		t.Fatal("notice reported after the group emptied")
	}
}
