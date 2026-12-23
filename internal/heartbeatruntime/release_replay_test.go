package heartbeatruntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func queuePath(f *runFixture) string {
	return filepath.Join(f.homes.Files.Root(), "context", "inbox_queue.jsonl")
}

// Keep another chat's item open: the log truncates on the last settle.
func queueForRelease(f *runFixture) {
	queueOne(f, savedFixture{})
	chat, id := f.chat, f.id
	made, err := f.inbox.NewConversation(context.Background(), seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: chat.Endpoint}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.chat.ConversationID = made.Conversation.ConversationID
	f.createSchedule()
	queueOne(f, savedFixture{})
	f.chat, f.id = chat, id
}

func blockFile(t *testing.T, path string) func() {
	t.Helper()
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".saved", path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReleaseBeforeWithdrawalRestart(t *testing.T) {
	inProcesses(t, func(f *runFixture, _ savedFixture) {
		queueForRelease(f)
		// Stop at the settings write inside StopWakeAfterSave.
		f.end(seam.HeartbeatResolutionOperatorReleased, "wake_stopped")
	}, checkWithdrawn, checkStillGone)
}

func TestReleaseSettleFailedRestart(t *testing.T) {
	inProcesses(t, func(f *runFixture, _ savedFixture) {
		queueForRelease(f)
		unblock := blockFile(t, queuePath(f))
		_, err := f.service.Release(context.Background(), f.chat.Endpoint, seam.HeartbeatReleaseCommand{CommandID: seam.NewOpaqueID(), OccurrenceID: f.last().OccurrenceID})
		unblock()
		if err != nil || !strings.Contains(f.logs.String(), "conversation.inbox.queue_settle_failed") || len(f.queued()) != 0 {
			t.Fatalf("release with failed settle: %v\n%s", err, f.logs.String())
		}
	}, checkWithdrawn, checkStillGone)
}

func checkGone(f *runFixture, saved savedFixture) {
	if err := f.inbox.RestoreDurableInbox(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	_, live := f.inbox.ReadInboxItem(saved.Wake)
	if items := f.queued(); live || len(items) != 0 || f.last().Resolution != seam.HeartbeatResolutionOperatorReleased {
		f.t.Fatalf("released wake %s live=%v ready for delivery=%d", saved.Wake, live, len(items))
	}
}

func checkWithdrawn(f *runFixture, saved savedFixture) {
	checkGone(f, saved)
	data, err := os.ReadFile(queuePath(f))
	if err != nil || !strings.Contains(string(data), `"op":"settled","item_id":"`+string(saved.Wake)+`","cause":"source_withdrawn"`) {
		f.t.Fatalf("missing withdrawal settle: %v", err)
	}
	for _, field := range []string{"conversation.inbox.schedule_withdrawn", "schedule_id=" + string(saved.Schedule), "occurrence_id=" + string(saved.Occurrence), "item_id=" + string(saved.Wake), "cause=source_withdrawn"} {
		if !strings.Contains(f.logs.String(), field) {
			f.t.Fatalf("missing %s: %s", field, f.logs.String())
		}
	}
}

func checkStillGone(f *runFixture, saved savedFixture) {
	checkGone(f, saved)
	if strings.Contains(f.logs.String(), "conversation.inbox.schedule_withdrawn") {
		f.t.Fatal("second restart found the same open wake")
	}
}

func checkOffered(f *runFixture, saved savedFixture) {
	if items := f.queued(); len(items) != 1 || items[0].ItemID != saved.Wake {
		f.t.Fatal("original wake not offered")
	}
}

func TestScheduleReplayUnresolved(t *testing.T) { inProcesses(t, queueOne, checkOffered) }

func TestScheduleReplayCompleted(t *testing.T) {
	inProcesses(t, func(f *runFixture, s savedFixture) {
		queueOne(f, s)
		f.end(seam.HeartbeatResolutionCompleted, "")
	}, checkOffered)
}

func TestScheduleReplayUnreadable(t *testing.T) {
	inProcesses(t, queueOne, func(f *runFixture, s savedFixture) {
		unblock := blockFile(t, filepath.Join(f.homes.Files.Root(), "settings.json"))
		defer unblock()
		checkOffered(f, s)
		if log := f.logs.String(); !strings.Contains(log, "conversation.inbox.schedule_read_failed") || !strings.Contains(log, "read saved schedules") {
			t.Fatalf("missing read failure: %s", log)
		}
	})
}
