//go:build windows

package jobprocess

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, matching the Windows SDK ABI.
type accounting struct {
	UserTime, KernelTime, PeriodUser, PeriodKernel                   int64
	PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
}

func (p *process) observe() {
	result := seam.JobProcessExit{}
	var observedErr error
	var escapedCancelBound bool
	// Group membership is polled every 25 ms; its changes are counted for the
	// one end line instead of a line per change.
	var membershipChanges int
	var peakActive uint32
	var members memberCensus
	defer members.close()
	var escapes escapeWatch
	defer func() {
		if recover() != nil {
			observedErr = errors.Join(observedErr, failure("observer_panic", errors.New("process observation was interrupted")))
		}
		result.Notice = p.starts.finish()
		result.ObservedAt = time.Now().UTC()
		escapeFields := p.escapes.fill(&result)
		p.result, p.resultErr, p.escapedCancelBound = result, observedErr, escapedCancelBound
		close(p.done)
		// A failing diagnostic cannot suppress the immutable observation.
		defer func() { _ = recover() }()
		fields := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken,
			"root_exited", result.RootExited, "group_empty", result.GroupEmpty, "output_drain_complete", result.OutputDrainComplete,
			"membership_changes", membershipChanges, "peak_active_processes", peakActive}
		fields = append(fields, escapeFields...)
		if result.RootExitCode != nil {
			fields = append(fields, "root_exit_code", *result.RootExitCode)
		}
		_, survivorDrain := observedErr.(escapedPipeDrainTimeout)
		if observedErr != nil && !survivorDrain {
			fields = append(fields, errorFields(observedErr)...)
			fields = append(fields, "effect", "job outcome recorded without full process evidence")
			p.log.Error("job observation ended with incomplete evidence", fields...)
		} else if result.GroupEmpty {
			p.log.Info("job process group observed terminal", fields...)
		} else {
			// The termination owner already logged the survivor ERROR. This
			// receipt reports bounded observation, not a clean group exit.
			if survivorDrain {
				fields = append(fields, "effect", observedErr.Error())
			}
			p.log.Info("job observation ended with escaped descendants unconfirmed", fields...)
		}
	}()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	lastActive := uint32(^uint32(0))
	var watch foreignWatch
	for tick := 0; ; tick++ {
		exited, code, counts, err := p.snapshot()
		if err == nil && counts.ActiveProcesses != lastActive {
			p.noteMembers(&members)
		}
		if exited && !result.RootExited {
			result.RootExited, result.RootExitCode = true, &code
			p.recordRootExit(code)
			p.log.Info("job root exit observed", "module", "jobs", "pid", p.id.PID, "root_exit_code", code,
				"active_processes", counts.ActiveProcesses, "group_terminal", err == nil && counts.ActiveProcesses == 0,
				"descendants_running", err == nil && counts.ActiveProcesses > 0)
			if code != 0 {
				p.logNonzeroExit(&members, code, counts)
			}
		}
		if err != nil {
			observedErr = err
			return
		}
		if counts.ActiveProcesses != lastActive {
			membershipChanges++
			peakActive = max(peakActive, counts.ActiveProcesses)
			lastActive = counts.ActiveProcesses
		}
		// Descendants that left the job are looked for every tick for 2 s, then
		// on the census cadence (escapeScanDue); the group has not ended while
		// one of them runs.
		censusTick := tick%censusTicks(tick) == 0
		if counts.ActiveProcesses == 0 && result.RootExited {
			if p.escapesEnded(&escapes) {
				result.GroupEmpty = true
				break
			}
			if p.escapes.terminationSurvivors() {
				escapedCancelBound = true
				break
			}
		} else if escapeScanDue(tick) {
			p.watchEscapes(&escapes)
		}
		// After the root exits, other jobs' processes counted in this job (a
		// shared packaged-app environment) are told apart from its own: every
		// 250 ms for the first 10 s of the observation, then every 2 s.
		if result.RootExited && counts.ActiveProcesses > 0 && censusTick {
			ended := p.escapesEnded(&escapes)
			if (ended || p.escapes.terminationSurvivors()) && p.ownGroupEnded(&watch, counts.ActiveProcesses) {
				result.GroupEmpty, escapedCancelBound = ended, !ended
				break
			}
		}
		select {
		case <-ticker.C:
		case <-p.force:
			observedErr = failure("close_observation_timeout", errors.New("group terminal not qualified before cleanup"))
			return
		}
	}
	result.OutputDrainComplete, observedErr = p.drain(escapedCancelBound)
}

func (p *process) snapshot() (bool, int64, accounting, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var counts accounting
	wait, err := windows.WaitForSingleObject(p.root, 0)
	if err != nil {
		return false, 0, counts, failure("root_observation", err)
	}
	if wait == uint32(windows.WAIT_TIMEOUT) {
		err = p.groupSnapshot(&counts)
		return false, 0, counts, err
	}
	if wait != windows.WAIT_OBJECT_0 {
		return false, 0, counts, failure("root_wait_result", fmt.Errorf("unexpected wait status %d", wait))
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.root, &code); err != nil {
		return false, 0, counts, failure("root_exit_code", err)
	}
	err = p.groupSnapshot(&counts)
	return true, int64(code), counts, err
}

// Called only while mu holds the exact native owner.
func (p *process) groupSnapshot(counts *accounting) error {
	if !p.assigned {
		return failure("membership_unconfirmed", seam.ErrJobProcessMembershipUnknown)
	}
	if err := windows.QueryInformationJobObject(p.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(counts)), uint32(unsafe.Sizeof(*counts)), nil); err != nil {
		return failure("group_observation", err)
	}
	return nil
}

// Holding a pipe open is a second effect of the same survivor, not a second
// broken process. Keep the drain error in Wait and its observation receipt.
type escapedPipeDrainTimeout struct{ error }

func (p *process) drain(escapedCancelBound bool) (bool, error) {
	// Neither a deadline nor closing the file itself proves callbacks quiescent.
	// A prompt sink must return before publication of terminal output facts.
	defer func() { <-p.readersDone }()
	// This deadline starts after the root and owned members exit. If an
	// escapee survived cancel, it can still hold a pipe outside the group.
	timer := time.NewTimer(seam.JobPipeDrainTimeout)
	defer timer.Stop()
	var joined error
	for completed := 0; completed < 2; completed++ {
		select {
		case result := <-p.pipeDone:
			joined = errors.Join(joined, result.err)
			p.log.Debug("job output pipe settled", "module", "jobs", "pid", p.id.PID,
				"source", result.source, "bytes", result.bytes, "complete", result.err == nil)
		case <-timer.C:
			cause := errors.New("pipe drain deadline elapsed")
			holders := p.drainHolders()
			if holders != "" {
				cause = fmt.Errorf("pipe drain deadline elapsed; escaped descendants still running with the inherited output pipes: %s", holders)
			}
			closeErr := p.pipes.closeReaders()
			if escapedCancelBound && holders != "" && joined == nil && closeErr == nil {
				return false, escapedPipeDrainTimeout{cause}
			}
			return false, errors.Join(joined, closeErr, failure("output_drain_timeout", cause))
		case <-p.force:
			return false, errors.Join(joined, p.pipes.closeReaders(), failure("output_drain_closed", errors.New("cleanup interrupted output drain")))
		}
	}
	return joined == nil, joined
}
