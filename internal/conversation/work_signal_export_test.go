package conversation

// SignalWorkForTest reports a work change as its producer would, for the executor tests in package
// conversation_test.
func SignalWorkForTest(change WorkChange) { signalWork(change) }
