package jobcontrol

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type historyTestStore struct {
	seam.JobRepository
	job    seam.JobRecord
	page   seam.JobActionPage
	err    error
	target seam.JobTarget
	cursor string
	limit  int
}

func (s *historyTestStore) Get(_ context.Context, target seam.JobTarget) (seam.JobRecord, error) {
	if target != s.job.JobTarget {
		return seam.JobRecord{}, errors.New("wrong target")
	}
	return s.job, nil
}

func (s *historyTestStore) ActionPage(_ context.Context, target seam.JobTarget, cursor string, limit int) (seam.JobActionPage, error) {
	s.target, s.cursor, s.limit = target, cursor, limit
	return s.page, s.err
}

type historyTestOutput struct{ seam.JobOutputRepository }

func (historyTestOutput) Inspect(context.Context, seam.JobTarget) (seam.JobOutputCoverage, error) {
	return seam.JobOutputCoverage{}, nil
}

func TestActionHistoryFailureDoesNotRemoveStop(t *testing.T) {
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	job := seam.JobRecord{JobTarget: target, State: seam.JobRunning,
		JobStartIntent: seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "p", HostID: "h"}, Owner: seam.HostProcessIdentity{MachineID: "machine"}}}
	store := &historyTestStore{job: job, err: errors.New("history unavailable")}
	a := &Authority{Options: Options{Store: store, OutputStore: historyTestOutput{}, Owner: seam.HostProcessIdentity{MachineID: "machine"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		live: map[seam.JobTarget]*execution{target: {done: make(chan struct{})}}}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}
	status, err := a.Status(context.Background(), actor, target)
	if err != nil || !status.CanCancel || status.ActionsError == "" {
		t.Fatalf("status with failed history: %+v, %v", status, err)
	}
	store.err = nil
	store.page = seam.JobActionPage{Actions: []seam.JobAction{{}}, NextCursor: "older"}
	status, err = a.Status(context.Background(), actor, target)
	if err != nil || len(status.Actions) != 1 || status.ActionsNextCursor != "older" || store.limit != 50 {
		t.Fatalf("latest history: %+v, %v", status, err)
	}
	_, err = a.ActionsPage(context.Background(), actor, seam.JobActionPageQuery{JobTarget: target, Cursor: "older", Limit: 12})
	if err != nil || store.target != target || store.cursor != "older" || store.limit != 12 {
		t.Fatalf("exact older page: target=%+v cursor=%q limit=%d err=%v", store.target, store.cursor, store.limit, err)
	}
	actor.Endpoint.PrincipalID = "other"
	if _, err = a.ActionsPage(context.Background(), actor, seam.JobActionPageQuery{JobTarget: target}); err == nil {
		t.Fatal("other principal could read history")
	}
}
