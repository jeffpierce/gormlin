//go:build windows

package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestUnreadableActionHistoryDoesNotBlockOwnedStopOrDetach(t *testing.T) {
	for _, kind := range []string{"stop", "detach"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			h, err := homes.Open(t.TempDir(), log)
			if err != nil {
				t.Fatal(err)
			}
			owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
			store := jobs.NewStore(h, log)
			intent := seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}}
			var target seam.JobTarget
			var waiter seam.JobWaiter
			if kind == "stop" {
				admission, err := store.Admit(ctx, intent)
				if err != nil {
					t.Fatal(err)
				}
				target = admission.Job.JobTarget
			} else {
				parent := seam.JobParent{OperationID: "op", CommandID: "cmd", UsageAttemptID: "usage", Conversation: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a"}, Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("1")}
				admission, err := store.AdmitForeground(ctx, intent, seam.JobForegroundIntent{Parent: parent, ExecutionDeadline: time.Now().Add(time.Hour)})
				if err != nil {
					t.Fatal(err)
				}
				target, waiter = admission.Job.JobTarget, admission.Waiter
			}
			path := createDamagedActionHistory(t, h.Files.Root(), target)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				t.Fatal(err)
			}
			handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			process := &observedStopProcess{stopped: make(chan struct{})}
			record := seam.JobRecord{JobTarget: target}
			record.Owner = owner
			e := &execution{job: record, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{}), transferred: make(chan struct{})}
			close(e.ready)
			a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
			if kind == "stop" {
				got, err := a.Cancel(ctx, seam.JobCancelCommand{JobTarget: target, CommandID: "stop-unreadable"})
				if err != nil || len(got.Action.Receipt.ReplayIdentityUncertainties) == 0 {
					windows.CloseHandle(handle)
					t.Fatalf("Stop: %+v %v", got, err)
				}
				select {
				case <-process.stopped:
				case <-time.After(5 * time.Second):
					windows.CloseHandle(handle)
					t.Fatal("Stop did not reach owned process")
				}
				a.controls.Wait()
			} else {
				got, err := a.Detach(ctx, seam.JobDetachCommand{CommandID: "detach-unreadable", Target: waiter.JobWaiterTarget, Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}})
				if err != nil || got.Waiter.State != seam.JobWaiterTransferred || len(got.Action.Receipt.ReplayIdentityUncertainties) == 0 {
					windows.CloseHandle(handle)
					t.Fatalf("Detach: %+v %v", got, err)
				}
				select {
				case <-e.transferred:
				default:
					windows.CloseHandle(handle)
					t.Fatal("Detach did not release waiter")
				}
			}
			if err = windows.CloseHandle(handle); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("unreadable original changed: %v", err)
			}
			page, err := store.ActionPage(ctx, target, "", 10)
			if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown {
				t.Fatalf("history incomplete state: %+v %v", page, err)
			}
		})
	}
}
