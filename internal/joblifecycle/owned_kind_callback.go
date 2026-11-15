package joblifecycle

// Owned kind actions retain their exact per-ID registration while the
// service mutex is released. Reacquire even when an owner callback panics.
func (s *Service) callOwned(fn func() (func(), error)) (func(), error) {
	s.mu.Unlock()
	defer s.mu.Lock()
	return fn()
}
func (s *Service) callOwnedError(fn func() error) error {
	s.mu.Unlock()
	defer s.mu.Lock()
	return fn()
}
