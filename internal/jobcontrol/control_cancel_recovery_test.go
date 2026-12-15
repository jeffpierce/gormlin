package jobcontrol

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func fillLiveStopIndex(e *execution) {
	for i := range seam.JobMaxActionsPerJob {
		stop, _ := e.reserveStop(seam.OpaqueID(fmt.Sprintf("indexed-%d", i)))
		close(stop.recorded)
	}
}

func TestOverflowStopWithUnknownHistory(t *testing.T) {
	process := &recordingProcess{}
	rig := newLiveStopRig(t, process)
	e := rig.a.live[rig.target]
	fillLiveStopIndex(e)
	root := filepath.Dir(filepath.Dir(filepath.Dir(rig.file)))
	createDamagedActionHistory(t, root, rig.target)
	ctx := context.Background()
	for range 2 {
		_, err := rig.a.Cancel(ctx, stopper(rig.target, "unknown-stop"))
		if err == nil || errorCode(err) != seam.CodeJobConflict {
			t.Errorf("expected ambiguous Stop refusal, got %v", err)
		}
	}
	rig.a.controls.Wait()
	job, err := rig.a.Store.Get(ctx, rig.target)
	if err != nil || job.CancelRequested || e.cancelIntent.Load() || process.calls.Load() != 0 {
		t.Fatalf("stored=%t live=%t calls=%d err=%v", job.CancelRequested, e.cancelIntent.Load(), process.calls.Load(), err)
	}
}

func TestOverflowStopRequiresFreshJournalAdmission(t *testing.T) {
	process := &recordingProcess{}
	rig := newLiveStopRig(t, process)
	e := rig.a.live[rig.target]
	fillLiveStopIndex(e)
	command := stopper(rig.target, "overflow")
	func() {
		defer filestore.SetFileBoundForTest(int(rig.fileSize(t)))()
		for range 2 {
			if _, err := rig.a.Cancel(context.Background(), command); err == nil {
				t.Error("overflow without a journal admission should report the store error")
			}
		}
		rig.a.controls.Wait()
		if calls := process.calls.Load(); calls != 0 || e.cancelIntent.Load() {
			t.Fatalf("overflow changed live state before admission: terminate calls=%d, intent=%t", calls, e.cancelIntent.Load())
		}
	}()
	if !strings.Contains(rig.logs.String(), "no native stop issued without journal admission") {
		t.Fatal("missing overflow refusal decision in the log")
	}
	saved := rig.stop(t, "overflow")
	if saved.Replayed || saved.Action.Receipt.ReceiptID == "" || process.calls.Load() != 1 {
		t.Fatalf("fresh overflow admission=%+v, terminate calls=%d", saved, process.calls.Load())
	}
	replay := rig.stop(t, "overflow")
	if !replay.Replayed || replay.Action.Receipt.ReceiptID != saved.Action.Receipt.ReceiptID ||
		replay.Action.State != seam.JobActionRequested || process.calls.Load() != 1 {
		t.Fatalf("overflow replay=%+v, terminate calls=%d", replay, process.calls.Load())
	}
}

var errTestStopRefused = errors.New("test process refused termination")

type blockedStopFollowUp struct {
	panicBoundaryProcess
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
	result  error
}

func (p *blockedStopFollowUp) Terminate(context.Context) error {
	if p.calls.Add(1) != 2 {
		return errTestStopRefused
	}
	close(p.entered)
	<-p.release
	return p.result
}

// uncertainCancelSave models a write that committed but failed to return its admission.
type uncertainCancelSave struct {
	seam.JobRepository
	failed atomic.Bool
}

func (s *uncertainCancelSave) AdmitCancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	got, err := s.JobRepository.AdmitCancel(ctx, command)
	if err == nil && s.failed.CompareAndSwap(false, true) {
		return seam.JobCancelAdmission{}, errors.New("test could not confirm the saved receipt")
	}
	return got, err
}

func TestRecoveredStopRecordsOriginalFollowUpOutcome(t *testing.T) {
	for _, tc := range []struct {
		name         string
		writeReached bool
		waitForEnd   bool
		result       error
		wantState    seam.JobActionState
		wantReason   string
	}{
		{"completed refusal", false, true, errTestStopRefused, seam.JobActionFailed, "termination_request_failed"},
		{"in-flight success", false, false, nil, seam.JobActionRequested, "termination_requested"},
		{"unconfirmed save", true, false, errTestStopRefused, seam.JobActionFailed, "termination_request_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &blockedStopFollowUp{entered: make(chan struct{}), release: make(chan struct{}), result: tc.result}
			rig := newLiveStopRig(t, p)
			release := sync.OnceFunc(func() { close(p.release) })
			t.Cleanup(func() {
				release()
				rig.a.controls.Wait()
			})
			if tc.writeReached {
				rig.a.Store = &uncertainCancelSave{JobRepository: rig.a.Store}
			}
			command := stopper(rig.target, "recover")
			first, err := func() (seam.JobCancelAdmission, error) {
				if !tc.writeReached {
					defer filestore.SetFileBoundForTest(int(rig.fileSize(t)))()
				}
				return rig.a.Cancel(context.Background(), command)
			}()
			if err != nil || first.Disposition != seam.JobCancelStopFailed || first.Action.Receipt.ReceiptID != "" {
				t.Fatalf("original stop=%+v, err=%v", first, err)
			}
			select {
			case <-p.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("original follow-up never reached the process")
			}
			if tc.waitForEnd {
				release()
				rig.a.controls.Wait()
			}

			saved, err := rig.a.Cancel(context.Background(), command)
			if err != nil || saved.Replayed != tc.writeReached || saved.Action.Receipt.ReceiptID == "" {
				t.Fatalf("recovered admission=%+v, err=%v", saved, err)
			}
			if !tc.waitForEnd {
				pending, err := rig.a.Cancel(context.Background(), command)
				if err != nil || !pending.Replayed || pending.Action.Receipt.ReceiptID != saved.Action.Receipt.ReceiptID ||
					pending.Action.State != seam.JobActionAdmitted {
					t.Fatalf("replay during the original follow-up=%+v, err=%v", pending, err)
				}
			}
			release()
			rig.a.controls.Wait()

			got := rig.stop(t, "recover")
			if !got.Replayed || got.Action.Receipt.ReceiptID != saved.Action.Receipt.ReceiptID ||
				got.Action.State != tc.wantState || got.Action.ReasonCode != tc.wantReason || p.calls.Load() != 2 {
				t.Fatalf("final replay=%+v, native requests=%d, want state=%s reason=%s and 2 requests",
					got, p.calls.Load(), tc.wantState, tc.wantReason)
			}
			if count := strings.Count(rig.logs.String(), "job stop receipt recovered"); count != 1 {
				t.Fatalf("receipt recovery logged %d times, want 1", count)
			}
		})
	}
}
