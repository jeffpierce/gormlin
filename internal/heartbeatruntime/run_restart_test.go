package heartbeatruntime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// savedFixture is what the next process needs to open the same schedule.
type savedFixture struct {
	Conversation, Schedule, Occurrence, Wake seam.OpaqueID
	Now                                      time.Time
}

// inProcesses runs each step in a test process of its own on one data folder,
// so the inbox, the accepted turns and the schedule store all start again the
// way they do when the app is closed and opened.
func inProcesses(t *testing.T, steps ...func(*runFixture, savedFixture)) {
	t.Helper()
	if name := os.Getenv("GORMLIN_RUN_RESTART_STEP"); name != "" {
		root := os.Getenv("GORMLIN_RUN_RESTART_ROOT")
		var saved savedFixture
		if data, err := os.ReadFile(filepath.Join(root, "step.json")); err == nil {
			if err = json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
		}
		f := openRunFixture(t, root, saved.Conversation)
		if saved.Schedule == "" {
			f.createSchedule()
		} else {
			f.id, f.now = saved.Schedule, saved.Now
		}
		steps[int(name[0]-'0')](f, saved)
		last := f.last()
		data, _ := json.Marshal(savedFixture{f.chat.ConversationID, f.id, last.OccurrenceID, last.WakeOriginID, f.now})
		if err := os.WriteFile(filepath.Join(root, "step.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	root := t.TempDir()
	for i := range steps {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), "GORMLIN_RUN_RESTART_STEP="+string(rune('0'+i)), "GORMLIN_RUN_RESTART_ROOT="+root)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("process %d: %v\n%s", i, err, out)
		}
	}
}

func queueOne(f *runFixture, _ savedFixture) {
	f.pass(0)
	if len(f.queued()) != 1 {
		f.t.Fatalf("no run was queued: %+v", f.last())
	}
}

// stillQueued is a restart with the next due in it: the first run waits in the
// inbox alone, open, with nothing to alert about.
func stillQueued(f *runFixture, saved savedFixture) {
	f.t.Helper()
	f.pass(time.Hour)
	f.pass(time.Second)
	o, items := f.last(), f.queued()
	if o.OccurrenceID != saved.Occurrence || heartbeat.RunEnded(o) || len(items) != 1 || items[0].ItemID != saved.Wake {
		f.t.Fatalf("the run queued before the restart: %+v\ninbox: %+v", o, items)
	}
	if got := f.service.ScheduleAlerts(context.Background()); len(got) != 0 {
		f.t.Fatalf("a run that is still queued raised %+v", got)
	}
	if logs := f.logs.String(); strings.Count(logs, "msg=heartbeat.run_kept_after_restart") != 1 || strings.Contains(logs, "level=WARN") {
		f.t.Fatalf("want one line for the kept run and no warning:\n%s", logs)
	}
}

// accept hands the queued run to a turn, as the inbox does when it starts one.
func accept(f *runFixture) seam.Accepted {
	f.t.Helper()
	ctx, items := context.Background(), f.queued()
	at, err := f.inbox.ReadConversationCoordinate(ctx, f.chat.ConversationID)
	if err != nil {
		f.t.Fatal(err)
	}
	cmd := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand}, CommandID: seam.NewOpaqueID(), ConversationID: at.ConversationID, StandingAgentID: at.StandingAgentID,
		ConversationHeadID: at.HeadID, ExpectedConversationGeneration: at.Generation, MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.chat}, InboxItems: []seam.OpaqueID{items[0].ItemID}, InboxBatch: items, Input: seam.InboxContent(items)}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID()}, CommandID: cmd.CommandID, ConversationID: at.ConversationID,
		StandingAgentID: at.StandingAgentID, ConversationHeadID: at.HeadID, ExpectedConversationGeneration: at.Generation, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		State: seam.AcceptanceAccepted, ReceiptID: seam.NewOpaqueID()}
	if err = f.inbox.BeginDispatch(ctx, cmd, accepted); err != nil {
		f.t.Fatal(err)
	}
	if err = f.inbox.FinishInbox(ctx, cmd.InboxItems, accepted.OperationID, seam.InboxStateDelivered, ""); err != nil {
		f.t.Fatal(err)
	}
	return accepted
}

func TestAQueuedRunSurvivesTwoRestartsAndEndsWithItsOwnResult(t *testing.T) {
	inProcesses(t, queueOne, stillQueued, stillQueued, func(f *runFixture, saved savedFixture) {
		stillQueued(f, saved)
		accepted := accept(f)
		f.pass(time.Hour)
		if o := f.last(); o.OccurrenceID != saved.Occurrence || heartbeat.RunEnded(o) {
			t.Fatalf("the run while the model answers it: %+v", o)
		}
		result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID, CreatedAt: time.Now().UTC()}, ConversationID: accepted.ConversationID, Outcome: seam.OutcomeCompleted, ReceiptID: accepted.ReceiptID}
		payload, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.inbox.AppendFrame(context.Background(), seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: accepted.ConversationID},
			OperationID: accepted.OperationID, SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: payload, CreatedAt: result.CreatedAt}); err != nil {
			t.Fatal(err)
		}
		f.pass(time.Second)
		ended, err := f.service.Store.ReadOccurrence(context.Background(), f.chat.Endpoint.PrincipalID, saved.Occurrence)
		if err != nil || ended.Resolution != seam.HeartbeatResolutionCompleted || ended.ResolutionReferenceID != accepted.ReceiptID {
			t.Fatalf("the answered run: %+v %v", ended, err)
		}
		if next := f.last(); next.DueSequence != 2 || len(f.service.ScheduleAlerts(context.Background())) != 0 {
			t.Fatalf("the due after it: %+v", next)
		}
		if n := strings.Count(f.logs.String(), "msg=heartbeat.occurrence_resolved"); n != 1 {
			t.Fatalf("%d lines for one end:\n%s", n, f.logs.String())
		}
	})
}

// endsOnce is a restart after which the run is over with one end, and the next
// due starts a run of its own.
func endsOnce(how seam.HeartbeatResolution, cause string, alerts int) func(*runFixture, savedFixture) {
	return func(f *runFixture, saved savedFixture) {
		f.t.Helper()
		f.pass(0)
		f.pass(time.Second)
		o := f.last()
		if o.OccurrenceID != saved.Occurrence || o.Resolution != how || o.HoldReason != cause {
			f.t.Fatalf("the run after the restart: %+v, want %s %s", o, how, cause)
		}
		if got := f.service.ScheduleAlerts(context.Background()); len(got) != alerts {
			f.t.Fatalf("alerts = %+v, want %d", got, alerts)
		}
		if logs := f.logs.String(); strings.Count(logs, "msg=heartbeat.occurrence_resolved") != 1 || strings.Contains(logs, "level=WARN") {
			f.t.Fatalf("want one end and no warning:\n%s", logs)
		}
		f.pass(time.Hour)
		if next := f.last(); next.DueSequence != 2 || heartbeat.RunEnded(next) || len(f.queued()) != 1 {
			f.t.Fatalf("the next due: %+v", next)
		}
	}
}

func TestAWorkingRunIsCutOffByARestart(t *testing.T) {
	inProcesses(t, func(f *runFixture, _ savedFixture) {
		queueOne(f, savedFixture{})
		accept(f)
		f.pass(time.Second)
		if heartbeat.RunEnded(f.last()) {
			t.Fatalf("the working run: %+v", f.last())
		}
	}, endsOnce(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason, 1))
}

// editInboxLog changes the saved inbox while no process has it open.
func editInboxLog(root string, edit func(string) string) error {
	path := filepath.Join(root, "context", "inbox_queue.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(edit(string(data))), 0o600)
}

func TestAQueuedRunWhoseItemIsGoneAfterARestart(t *testing.T) {
	root := os.Getenv("GORMLIN_RUN_RESTART_ROOT")
	then := func(edit func(string) string) func(*runFixture, savedFixture) {
		return func(f *runFixture, saved savedFixture) {
			queueOne(f, saved)
			// The next process is the first to read the file again.
			if err := editInboxLog(root, edit); err != nil {
				t.Fatal(err)
			}
		}
	}
	settle := func(cause string) func(string) string {
		return func(text string) string {
			var line struct {
				ItemID string `json:"item_id"`
			}
			if err := json.Unmarshal([]byte(strings.SplitN(text, "\n", 2)[0]), &line); err != nil || line.ItemID == "" {
				t.Fatalf("queue log %q: %v", text, err)
			}
			return text + `{"op":"settled","item_id":"` + line.ItemID + `","cause":"` + cause + `"}` + "\n"
		}
	}
	t.Run("taken_back", func(t *testing.T) {
		inProcesses(t, then(settle("removed")), endsOnce(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason, 1))
	})
	t.Run("not_in_the_file", func(t *testing.T) {
		inProcesses(t, then(func(string) string { return "" }), endsOnce(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason, 1))
	})
	t.Run("conversation_deleted", func(t *testing.T) {
		inProcesses(t, then(settle("conversation_deleted")), endsOnce(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason, 1))
	})
	fail := func(cause string) func(*runFixture, savedFixture) {
		return func(f *runFixture, saved savedFixture) {
			queueOne(f, saved)
			if err := f.inbox.FinishInbox(context.Background(), []seam.OpaqueID{f.last().WakeOriginID}, "", seam.InboxStateFailed, cause); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("delivery_failed", func(t *testing.T) {
		inProcesses(t, fail("no_model"), endsOnce(seam.HeartbeatResolutionFailed, "inbox_delivery_failed: no_model", 1))
	})
	// The model had the request and had not answered it when the app stopped.
	t.Run("sent_but_not_answered", func(t *testing.T) {
		inProcesses(t, fail("provider_handoff_unconfirmed"), endsOnce(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason, 1))
	})
}

// While the saved inbox cannot be read, whether the run can still run is
// unknown: it stays open, blocks the next due and raises nothing.
func TestAnUnreadableInboxAfterARestartKeepsTheRunOpen(t *testing.T) {
	inProcesses(t, queueOne, func(f *runFixture, saved savedFixture) {
		path := filepath.Join(os.Getenv("GORMLIN_RUN_RESTART_ROOT"), "context", "inbox_queue.jsonl")
		if err := os.Rename(path, path+".kept"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if !f.pass(time.Hour) {
			t.Fatal("the unread inbox was not put on the backoff")
		}
		if o := f.last(); o.OccurrenceID != saved.Occurrence || heartbeat.RunEnded(o) || len(f.service.ScheduleAlerts(context.Background())) != 0 {
			t.Fatalf("the run while its inbox cannot be read: %+v", o)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".kept", path); err != nil {
			t.Fatal(err)
		}
		stillQueued(f, saved)
	})
}
