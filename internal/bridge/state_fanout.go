package bridge

import (
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const StateMobilePendingLimit = 4096

var (
	ErrStateFanoutClosed        = errors.New("state fanout closed")
	ErrStateSourcesAlreadyBound = errors.New("state sources already bound")
	ErrStateSubscriberDuplicate = errors.New("state subscriber duplicate")
	ErrStateSubscriberClosed    = errors.New("state subscriber closed")
	ErrStateSubscriberOptions   = errors.New("invalid state subscriber options")
	ErrStateSubscriberOverflow  = errors.New("state subscriber pending limit exceeded")
)

// PendingLimit is retained for callers of the historical API. The publisher
// coalesces by key and retains dirty states instead of closing on a full queue.
type StateSubscriptionOptions struct{ PendingLimit int }

// StateFanout owns host-lifetime source registration, never viewer work.
// Registry locks protect membership only; callbacks run against a snapshot.
type StateFanout struct {
	mu            sync.Mutex
	bindMu        sync.Mutex
	log           *slog.Logger
	bound, closed bool
	retiring      map[*StateSubscription]struct{}
	subscriptions map[*Router]*StateSubscription
}

func NewStateFanout(log *slog.Logger) *StateFanout {
	if log == nil {
		log = slog.Default()
	}
	return &StateFanout{log: log, subscriptions: make(map[*Router]*StateSubscription), retiring: make(map[*StateSubscription]struct{})}
}

func nilStateSource(source StateSource) bool {
	if source == nil {
		return true
	}
	v := reflect.ValueOf(source)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

// BindSources validates the entire list before any setter is invoked. The
// separate binding gate serializes shutdown without holding a registry lock
// across an authority callback. Setters have no acknowledgment contract.
func (f *StateFanout) BindSources(sources []StateSource) error {
	f.bindMu.Lock()
	defer f.bindMu.Unlock()
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return ErrStateFanoutClosed
	}
	if f.bound {
		f.mu.Unlock()
		return ErrStateSourcesAlreadyBound
	}
	for i, source := range sources {
		if nilStateSource(source) {
			f.mu.Unlock()
			return fmt.Errorf("%w: nil source at index %d", ErrStateSubscriberOptions, i)
		}
	}
	f.bound = true

	f.mu.Unlock()
	for _, source := range sources {
		source.SetStateChangeSink(f)
	}
	return nil
}

func (f *StateFanout) Changed(topic seam.StateTopic, scope string, revision int64) {
	f.TryChanged(topic, scope, revision)
}

// TryChanged performs no transport I/O or logging on the authority stack.
// Acceptance by any publisher is sufficient; no viewers is not a rollback.
func (f *StateFanout) TryChanged(topic seam.StateTopic, scope string, revision int64) bool {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return false
	}
	subs := make([]*StateSubscription, 0, len(f.subscriptions))
	for _, sub := range f.subscriptions {
		subs = append(subs, sub)
	}
	f.mu.Unlock()
	accepted := false
	for _, sub := range subs {
		if sub.publisher.TryChanged(topic, scope, revision) {
			accepted = true
		}
	}
	return accepted
}

func (f *StateFanout) Subscribe(router *Router, options StateSubscriptionOptions) (*StateSubscription, error) {
	if router == nil || options.PendingLimit < 0 {
		return nil, ErrStateSubscriberOptions
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, ErrStateFanoutClosed
	}
	if _, exists := f.subscriptions[router]; exists {
		return nil, ErrStateSubscriberDuplicate
	}
	p := router.StateChanges().(*statePublisher)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrStateSubscriberClosed
	}
	sub := &StateSubscription{fanout: f, router: router, publisher: p, joined: make(chan struct{})}
	f.subscriptions[router] = sub
	f.retiring[sub] = struct{}{}
	go sub.watch()
	return sub, nil
}

func (f *StateFanout) Close() {
	f.bindMu.Lock()
	f.mu.Lock()
	f.closed = true
	subs := make([]*StateSubscription, 0, len(f.retiring))
	for sub := range f.retiring {
		subs = append(subs, sub)
	}
	f.mu.Unlock()
	// StateSource has no unsubscribe API. Host composition owns config's
	// unsubscribe; leave other sources pointing at this fenced sink.
	f.bindMu.Unlock()
	// Fence every subscriber before joining any blocked posting body.
	for _, sub := range subs {
		sub.Stop()
	}
	for _, sub := range subs {
		sub.Close()
	}
}
