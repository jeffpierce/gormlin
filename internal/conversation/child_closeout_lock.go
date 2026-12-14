package conversation

import "context"

// closeoutLock is a mutex whose wait can end with the waiter's context. It is
// a one-slot channel: holding it means a token is in the channel.
type closeoutLock chan struct{}

// Orders rollover intent publication and result capture through their durable
// child-job writes. No producer or owner callback is invoked under this lock.
// A capture holds it across its job write, so production code takes it with
// lockChildCloseout and stops waiting when its caller's context ends.
var childCloseoutMu = make(closeoutLock, 1)

// lockContext takes a free lock even when ctx has ended, as Lock does; only a
// wait for a held lock ends early, with ctx.Err().
func (l closeoutLock) lockContext(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		return nil
	default:
	}
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Lock waits with no way out; tests use it to hold the lock around a call.
func (l closeoutLock) Lock() { l <- struct{}{} }

func (l closeoutLock) TryLock() bool {
	select {
	case l <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l closeoutLock) Unlock() {
	select {
	case <-l:
	default:
		panic("conversation: unlock of an unlocked child closeout lock")
	}
}

// lockChildCloseout takes childCloseoutMu for site. When the caller's context
// ends first, nothing is written and the context's error is returned, logged
// with what was waiting. attrs name the child or rollover the caller works on.
func (s *Store) lockChildCloseout(ctx context.Context, site string, attrs ...any) error {
	err := childCloseoutMu.lockContext(ctx)
	if err != nil && s != nil && s.log != nil {
		args := append([]any{"module", "conversation", "site", site}, attrs...)
		args = append(args, "cause", err.Error(),
			"effect", "stopped waiting for another child result or rollover write; this call wrote nothing and returns its context's error")
		s.log.Info("conversation.child.closeout_wait_ended", args...)
	}
	return err
}
