package bridge

// StateSubscription borrows the router's sole publisher. Done signals the
// admission fence, not completion of an already admitted PostToPage body.
// The transport must unblock that body before calling Close to join it.
type StateSubscription struct {
	fanout    *StateFanout
	router    *Router
	publisher *statePublisher
	joined    chan struct{}
}

func (s *StateSubscription) Stop() {
	s.publisher.Stop()
	s.remove()
}

func (s *StateSubscription) remove() {
	s.fanout.mu.Lock()
	delete(s.fanout.subscriptions, s.router)
	s.fanout.mu.Unlock()
}

func (s *StateSubscription) Close()                { s.Stop(); <-s.joined }
func (s *StateSubscription) Done() <-chan struct{} { return s.publisher.stop }
func (s *StateSubscription) Err() error            { return nil }

func (s *StateSubscription) watch() {
	<-s.Done()
	s.remove()
	// Diagnostics run off the authority stack, after the admission fence.
	s.fanout.log.Info("state.subscription.stopped", "module", "poll",
		"receipt", true, "decision", "publisher_stopped")
	s.publisher.Close()
	s.fanout.mu.Lock()
	delete(s.fanout.retiring, s)
	close(s.joined)
	s.fanout.mu.Unlock()
}
