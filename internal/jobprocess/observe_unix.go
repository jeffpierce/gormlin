//go:build unix

package jobprocess

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/procgroup"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (p *unixProcess) observe() {
	result := seam.JobProcessExit{}
	var observedErr error
	defer func() {
		if recover() != nil {
			observedErr = errors.Join(observedErr, failure("observer_panic", errors.New("process observation was interrupted")))
		}
		result.ObservedAt = time.Now().UTC()
		p.result, p.resultErr = result, observedErr
		close(p.done)
		// Diagnostics must not prevent publication or crash the host if a
		// configured handler panics after the observation is complete.
		defer func() { _ = recover() }()
		fields := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken,
			"containment", "process_group", "pgid", p.id.PID, "root_exited", result.RootExited,
			"group_empty", result.GroupEmpty, "output_drain_complete", result.OutputDrainComplete}
		if result.RootExitCode != nil {
			fields = append(fields, "root_exit_code", *result.RootExitCode)
		}
		if observedErr != nil {
			fields = append(fields, errorFields(observedErr)...)
			fields = append(fields, "effect", "job outcome recorded without full process evidence")
			p.log.Error("job observation ended with incomplete evidence", fields...)
		} else {
			p.log.Info("job process group observed terminal", fields...)
		}
	}()
	state, err := p.root.Wait()
	if err != nil {
		observedErr = failure("root_wait", err)
		return
	}
	result.RootExited = true
	code := int64(state.ExitCode())
	var signal string
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		signal = status.Signal().String()
		code = int64(128 + status.Signal())
	}
	result.RootExitCode = &code
	rootFields := []any{"module", "jobs", "pid", p.id.PID, "root_exit_code", code}
	if signal != "" {
		rootFields = append(rootFields, "signal", signal)
	}
	p.log.Info("job root exit observed", rootFields...)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		alive, err := procgroup.Alive(int(p.id.PID))
		if err != nil {
			observedErr = failure("group_observation", err)
			return
		}
		if !alive {
			result.GroupEmpty = true
			break
		}
		select {
		case <-ticker.C:
		case <-p.force:
			observedErr = failure("close_observation_timeout", errors.New("group terminal not qualified before cleanup"))
			return
		}
	}
	if p.cleanup != nil {
		p.cleanup()
	}
	result.OutputDrainComplete, observedErr = p.drain()
}

func (p *unixProcess) drain() (bool, error) {
	defer func() { <-p.readersDone }()
	timer := time.NewTimer(seam.JobPipeDrainTimeout)
	defer timer.Stop()
	var joined error
	for completed := 0; completed < 2; {
		select {
		case result := <-p.pipeDone:
			completed++
			joined = errors.Join(joined, result.err)
			p.log.Debug("job output pipe settled", "module", "jobs", "pid", p.id.PID,
				"source", result.source, "bytes", result.bytes, "complete", result.err == nil)
		case <-timer.C:
			return false, errors.Join(joined, p.pipes.closeReaders(), failure("output_drain_timeout", fmt.Errorf("pipe drain deadline elapsed")))
		case <-p.force:
			return false, errors.Join(joined, p.pipes.closeReaders(), failure("output_drain_closed", errors.New("cleanup interrupted output drain")))
		}
	}
	return joined == nil, joined
}
