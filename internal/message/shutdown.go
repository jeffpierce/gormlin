package message

import "github.com/jeffpierce/gormlin/internal/seam"

// requestShutdownCancellation stops every running context without disguising
// shutdown as an explicit operator Cancel. Parked jobs can therefore suspend
// their durable continuation. Queued jobs reach
// the normal cancel-before-start terminal path when a worker drains them.
func (a *Authority) requestShutdownCancellation() {
	a.mu.Lock()
	cancels := make([]func(), 0, len(a.inFlight))
	var cancelling []seam.OpaqueID
	for _, op := range a.inFlight {
		if !op.cancelRequested {
			op.cancelRequested = true
			op.shutdownCancellation = true
			cancelling = append(cancelling, op.conversationID)
		}
		// The context names its real cause, host shutdown, so a layer under it
		// never reads it as a requested cancel or a bare "context canceled".
		if causeFunc := op.cancelCauseFunc; causeFunc != nil {
			cancels = append(cancels, func() { causeFunc(hostShutdownContextCause()) })
		} else if op.cancelFunc != nil {
			cancels = append(cancels, op.cancelFunc)
		}
	}
	a.mu.Unlock()
	for _, conversationID := range cancelling {
		a.notifyWork(conversationID)
	}
	for _, cancel := range cancels {
		cancel()
	}
}

func (a *Authority) drainQueued() {
	for {
		job := a.popDispatch()
		if job == nil {
			return
		}
		<-job.ready
		a.mu.Lock()
		job.op.cancelRequested = true
		job.op.executionActive = true
		a.mu.Unlock()
		a.notifyWork(job.op.conversationID)
		a.runDispatch(job)
		a.finishDispatchExecution(job.op)
	}
}

// beginSend fences shutdown against synchronous acceptance publication. Close
// waits for these admissions before draining the queue, so a late Send cannot
// strand an accepted job or its runtime lease after workers have stopped.
func (a *Authority) beginSend() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return false
	}
	a.admissionWG.Add(1)
	return true
}
