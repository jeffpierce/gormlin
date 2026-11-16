package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// The control-write reservation never waits: it answers busy whenever another
// operation is inside the jobs home's file lock at that instant, which every
// read or write of any job file takes (another control checking its replay
// identity across all jobs, a Jobs listing, a job of another kind saving), and
// busy has no effect. The caller holds this job's mutation admission, so busy
// is never another control's decision on this job; it is waited out a short
// pause at a time. The file lock's holders never wait on the command-job locks
// held here, so the wait ends; the bound only keeps a stuck store from holding
// a control forever.
const (
	controlReserveWait     = 5 * time.Second
	controlReserveFirst    = 100 * time.Microsecond
	controlReserveMaxPause = 10 * time.Millisecond
)

type controlReserveWaited struct {
	attempts int
	waited   time.Duration
}

// reserveControlWrite takes the reservation for one control action, waiting
// out busy. Capacity, a closed store and every other refusal return at once.
func (s *Store) reserveControlWrite(ctx context.Context, expected, next jobfiles.Job) (*jobfiles.ControlWriteReservation, controlReserveWaited, error) {
	started := time.Now()
	pause := controlReserveFirst
	var waited controlReserveWaited
	for {
		waited.attempts++
		reservation, err := s.jobs.TryReserveControlWrite(ctx, expected, next)
		waited.waited = time.Since(started)
		if err == nil || !errors.Is(err, jobfiles.ErrFinalizationBusy) || waited.waited >= controlReserveWait {
			return reservation, waited, err
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, waited, errors.Join(ctx.Err(), err)
		case <-timer.C:
		}
		pause = min(pause*2, controlReserveMaxPause)
	}
}

// logReserveWait records a wait that was needed, after the locks are released.
func (s *Store) logReserveWait(jobID, commandID any, waited controlReserveWaited) {
	if waited.attempts < 2 {
		return
	}
	level := slog.LevelDebug
	if waited.waited >= 250*time.Millisecond {
		level = slog.LevelInfo
	}
	s.afterMutation(func() {
		s.log.Log(context.Background(), level, "job control write waited for the jobs home", "job_id", jobID, "command_id", commandID,
			"attempts", waited.attempts, "wait_ms", waited.waited.Milliseconds())
	})
}
