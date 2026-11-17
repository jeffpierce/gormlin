package statewatch

import "github.com/jeffpierce/gormlin/internal/seam"

// Signal holds at most one pending wake: any number of raises before the
// holder reads it are one wake. Raise never blocks.
type Signal struct {
	c      chan struct{}
	topics map[seam.StateTopic]bool
	hub    *Hub
}

func NewSignal() *Signal { return &Signal{c: make(chan struct{}, 1)} }

// C is received from when the signal was raised since it was last received.
func (s *Signal) C() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.c
}

// Raise marks the signal pending.
func (s *Signal) Raise() {
	if s == nil {
		return
	}
	select {
	case s.c <- struct{}{}:
	default:
	}
}

// Close stops the hub raising this signal.
func (s *Signal) Close() {
	if s != nil && s.hub != nil {
		s.hub.remove(s)
	}
}

// Relay raises to whenever from is raised, until stop closes. It lets one
// loop wait on changes reported through several owners.
func Relay(stop <-chan struct{}, from <-chan struct{}, to *Signal) {
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-from:
				to.Raise()
			}
		}
	}()
}
