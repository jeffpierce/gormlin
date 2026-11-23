package message

import "time"

// dispatchLoop starts accepted work in FIFO admission order. There is no
// dispatch ceiling; each operation has its own lifetime and cancel function.
func (a *Authority) dispatchLoop() {
	defer a.workerWG.Done()
	for {
		job := a.popDispatch()
		if job == nil {
			select {
			case <-a.cmdWake:
				continue
			case <-a.stopCh:
				a.drainQueued()
				return
			}
		}
		<-job.ready
		log := a.logWith(job.op.operationID, job.op.traceID)
		log.Info("message: command dequeued", "decision_point", "dispatch_start",
			"queue_depth", a.queueDepth(), "queue_wait_ms", time.Since(job.queuedAt).Milliseconds(), "bound", 0)
		select {
		case <-a.stopCh:
			a.mu.Lock()
			job.op.cancelRequested = true
			a.mu.Unlock()
			a.notifyWork(job.op.conversationID) // reads as cancelling
		default:
		}
		a.mu.Lock()
		job.op.executionActive = true
		a.mu.Unlock()
		a.notifyWork(job.op.conversationID) // a restored policy park stops reading as waiting while its worker runs
		a.activeWG.Add(1)
		go func() {
			defer a.activeWG.Done()
			a.runDispatch(job)
			a.finishDispatchExecution(job.op)
		}()
	}
}

func (a *Authority) queueDepth() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.queuedCount
}

func (a *Authority) popDispatch() *dispatchJob {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.cmdQueue) == 0 {
		return nil
	}
	job := a.cmdQueue[0]
	a.pendingExecutions++
	a.cmdQueue[0] = nil
	a.cmdQueue = a.cmdQueue[1:]
	if a.queuedCount > 0 {
		a.queuedCount--
	}
	return job
}

func (a *Authority) finishDispatchExecution(op *opState) {
	if op == nil {
		return
	}
	a.mu.Lock()
	op.executionActive = false
	a.pendingExecutions--
	a.mu.Unlock()
	a.notifyWork(op.conversationID)
}
