//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func (p *process) ObserveCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for !p.closeMu.TryLock() {
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return seam.JobProcessExit{}, ctx.Err()
		case <-timer.C:
		}
	}
	defer p.closeMu.Unlock()
	return p.observeCleanup(ctx)
}

func (p *process) observeCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobProcessExit{}, err
	}
	// Never race immutable Wait publication or claim callbacks are quiescent.
	select {
	case <-p.done:
	case <-ctx.Done():
		return seam.JobProcessExit{}, ctx.Err()
	}
	exit, _ := p.final()
	if p.cleanup.RootExited && p.cleanup.GroupEmpty {
		return copyCleanup(p.cleanup), nil
	}
	if exit.RootExited && exit.GroupEmpty {
		p.cleanup = exit
		return copyCleanup(exit), nil
	}
	if p.cleanup.RootExited {
		exit.RootExited = true
	}
	if exit.RootExitCode == nil && p.cleanup.RootExitCode != nil {
		exit.RootExitCode = p.cleanup.RootExitCode
	}
	exited, code, counts, err := p.snapshot()
	if exited {
		exit.RootExited = true
		if exit.RootExitCode == nil {
			exit.RootExitCode = &code
		}
	}
	// An empty job object is not the group's end while a descendant that left
	// the job still runs (gormlin_bugs:537).
	escaped := names(p.escapes.runningEscapes())
	if err == nil && exited && counts.ActiveProcesses == 0 && len(escaped) > 0 {
		err = failure("escaped_descendants_running", fmt.Errorf("descendants that left the job still run: %s", strings.Join(escaped, ",")))
	} else if err == nil && exited && counts.ActiveProcesses == 0 {
		select {
		case <-p.readersDone:
			exit.GroupEmpty = true
		default:
			err = failure("cleanup_callbacks_unjoined", errors.New("Close must join owned output callbacks before cleanup publication"))
		}
	}
	p.escapes.fill(&exit)
	exit.ObservedAt = time.Now().UTC()
	p.cleanup = exit
	return copyCleanup(exit), err
}

// EscapedCancellationObserved qualifies only the immutable observation: the
// owned members ended, an escapee missed the cancellation wait deadline,
// and local output callbacks returned. It does not claim the whole group ended.
func (p *process) EscapedCancellationObserved() bool {
	select {
	case <-p.done:
		return p.escapedCancelBound
	default:
		return false
	}
}

// ReleaseEscapedCancellationHandles drops the observer's exact handles, not
// the survivor or any launch resources. The job authority first durably saves
// the escapee witness before choosing an interrupted-and-retained outcome.
func (p *process) ReleaseEscapedCancellationHandles() error {
	if !p.EscapedCancellationObserved() {
		return failure("escape_release_unqualified", errors.New("bounded escape cancellation not observed"))
	}
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	if err := p.pipes.closeReaders(); err != nil {
		return err
	}
	p.mu.Lock()
	err := p.pipes.closeChildEnds()
	for _, owned := range []struct {
		stage  string
		handle *windows.Handle
	}{
		{"thread_handle_close", &p.thread}, {"root_handle_close", &p.root}, {"job_handle_close", &p.job},
	} {
		if *owned.handle == 0 {
			continue
		}
		if closeErr := closeNative(owned.stage, *owned.handle); closeErr != nil {
			err = errors.Join(err, closeErr)
		} else {
			*owned.handle = 0
		}
	}
	closed := p.job == 0
	p.mu.Unlock()
	if closed {
		unregisterJob(p)
		p.escapes.close()
	}
	return err
}

// Close is bounded and retryable. Failure retains the exact owner; callers
// retain their operation/temp resources instead of treating a request as proof.
func (p *process) Close() (result error) {
	p.closeMu.Lock()
	var notices []func()
	defer func() {
		prior := recover()
		p.closeMu.Unlock()
		if prior != nil {
			defer func() { panic(prior) }()
		}
		flushCloseNotices(notices)
	}()
	// A logger may have panicked after the native call returned. Reuse the
	// recorded request result; never issue that effect again merely to learn it.
	if p.closeRequestStarted {
		p.mu.Lock()
		if p.terminateKnown {
			p.closeRequestErr = p.terminateErr
		}
		p.mu.Unlock()
	}
	if p.root == 0 && p.job == 0 && p.thread == 0 && p.pipes.input == 0 && p.pipes.outWrite == 0 && p.pipes.errWrite == 0 {
		unregisterJob(p)
		readerErr := p.pipes.closeReaders()
		if readerErr != nil {
			return errors.Join(p.closeRequestErr, readerErr, failure("cleanup_unresolved", errors.New("reader close failed; callbacks remain unconfirmed")))
		}
		<-p.readersDone
		return errors.Join(p.closeRequestErr, readerErr)
	}
	groupEnded := p.cleanup.GroupEmpty
	select {
	case <-p.done:
		groupEnded = groupEnded || p.result.GroupEmpty
	default:
	}
	if !groupEnded && !p.closeRequestStarted {
		// A logger panic can occur after the native termination request. Keep
		// its outcome unknown and never issue the same effect again on retry.
		p.closeRequestStarted = true
		p.closeRequestErr = failure("terminate_unconfirmed", seam.ErrJobProcessTerminateUnconfirmed)
		var notice func()
		p.closeRequestErr, notice = p.terminateRequest(context.Background())
		if notice != nil {
			notices = append(notices, notice)
		}
	}
	var readerErr error
	timer := time.NewTimer(seam.JobPipeDrainTimeout + time.Second)
	select {
	case <-p.done:
		timer.Stop()
	case <-timer.C:
		p.forceOnce.Do(func() { close(p.force) })
		readerErr = p.pipes.closeReaders()
		if readerErr != nil {
			return errors.Join(p.closeRequestErr, readerErr, failure("cleanup_unresolved", errors.New("reader close failed; callbacks and group end remain unconfirmed")))
		}
		<-p.done
	}
	readerErr = errors.Join(readerErr, p.pipes.closeReaders())
	if readerErr != nil {
		return errors.Join(p.closeRequestErr, readerErr, failure("cleanup_unresolved", errors.New("reader close failed; callbacks remain unconfirmed")))
	}
	<-p.readersDone
	exit, observationErr := p.observeCleanup(context.Background())
	closeErr := errors.Join(readerErr, p.pipes.closeChildEnds(), p.closeRequestErr)
	p.mu.Lock()
	// The initial thread is never resumed here. Its failed close is retryable,
	// independent of whether root/group termination can be established.
	if p.thread != 0 {
		if err := closeNative("thread_handle_close", p.thread); err != nil {
			closeErr = errors.Join(closeErr, err)
		} else {
			p.thread = 0
		}
	}
	if exit.RootExited && exit.GroupEmpty {
		for _, owned := range []struct {
			name   string
			handle *windows.Handle
		}{{"root_handle_close", &p.root}, {"job_handle_close", &p.job}} {
			if *owned.handle == 0 {
				continue
			}
			if err := closeNative(owned.name, *owned.handle); err != nil {
				closeErr = errors.Join(closeErr, err)
			} else {
				*owned.handle = 0
			}
		}
	} else {
		closeErr = errors.Join(closeErr, observationErr, failure("cleanup_unresolved", errors.New("owned root/group end unconfirmed; handles and caller resources must be retained")))
	}
	jobClosed := p.job == 0
	p.mu.Unlock()
	if jobClosed {
		unregisterJob(p)
		p.escapes.close()
	}
	if closeErr != nil {
		notices = append(notices, func() {
			p.log.Error("job cleanup unresolved; owned handles retained", "module", "jobs", "pid", p.id.PID,
				"root_exited", exit.RootExited, "group_empty", exit.GroupEmpty, "cause", closeErr)
		})
	}
	return closeErr
}

var _ seam.JobProcessCleanupObserver = (*process)(nil)

func copyCleanup(exit seam.JobProcessExit) seam.JobProcessExit {
	if exit.RootExitCode != nil {
		code := *exit.RootExitCode
		exit.RootExitCode = &code
	}
	return exit
}
