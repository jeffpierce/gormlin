package webmcp

import "context"

const (
	producerInbound uint8 = 1 << iota
	producerIndex
	producerLifetimeFence
	allProducers = producerInbound | producerIndex | producerLifetimeFence
)

// Stop permanently fences page-call/discovery producers, unlike reversible Close:
// it cancels the owned producer lifetime and never permits Resume/replay. The
// synchronous portion is bounded state/cancellation work, not dependency I/O.
func (s *Service) Stop() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.closeAdmissionLocked(true)
		s.mu.Unlock()
		s.stopLifetime()
	})
}

// Retired is the actual producer/dependency completion witness, not evidence
// inferred from cancellation or an error return. The same service owns it
// through bounded wait expiry. External callers/native sources must separately
// be fenced and joined by composition before their dependencies are released.
func (s *Service) Retired() <-chan struct{} { return s.retired }

// WaitRetired observes completion only; it neither starts Stop nor discards a
// still-running owner when its caller's deadline expires.
func (s *Service) WaitRetired(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-s.retired:
		return nil
	default:
	}
	select {
	case <-s.retired:
		return nil
	case <-ctx.Done():
		select {
		case <-s.retired:
			return nil
		default:
			return ctx.Err()
		}
	}
}

// Install all owners before launching their bodies. The lifetime callback is
// also joined: a delayed final state push/log cannot outlive Palace/log/root.
func (s *Service) startProducers() {
	context.AfterFunc(s.lifetime, func() {
		defer s.producerReturned(producerLifetimeFence, "lifetime_fence")
		s.beginClose(true)
	})
	go func() {
		defer s.producerReturned(producerInbound, "inbound")
		s.run(s.lifetime)
	}()
	go func() {
		defer s.producerReturned(producerIndex, "discovery_index")
		s.index.run(s.lifetime)
	}()
}

func (s *Service) producerReturned(producer uint8, name string) {
	// Every dependency use precedes the completion publication. In particular,
	// never log or push after closing the channel that permits root disposal.
	s.log.Info("webmcp.service.producer_returned", "receipt", true, "producer", name)
	s.mu.Lock()
	s.producersReturned |= producer
	complete, retired := s.producersReturned == allProducers, s.retired
	s.mu.Unlock()
	if complete {
		s.log.Info("webmcp.service.retired", "receipt", true, "inbound_returned", true,
			"index_returned", true, "lifetime_fence_returned", true)
		close(retired)
	}
}

// This claim is serialized against permanent Stop; an already claimed write
// remains owned until the index body and its logging actually return.
func (s *Service) admitDiscoveryWrite() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.stopped && s.lifetime.Err() == nil
}
