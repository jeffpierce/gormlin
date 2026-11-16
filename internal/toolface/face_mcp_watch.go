// Gormlin-native; nothing ported.
//
// face_mcp_watch.go tells a listening client about a role edit without waiting
// for that client to send a request. The Palace announces no change to a
// standing agent, so while at least one client holds a subscriptions/listen
// stream that asked for tools/list_changed, the face asks one cheap question per
// interval: the role revision token (RoleRevisionFunc), compared for equality.
// Only when the token moves does it read the role and reconcile the tool set,
// which sends the notification when the set changed. A face given no revision
// reader reads the role itself each interval and compares the admitted set.
// While no such stream is open the watch reads nothing at all: it sleeps until
// one opens. Stop ends it and waits for it, so it never outlives its listener.
package toolface

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// roleWatchInterval is how long a role edit can wait before a listening client
// is told: one cheap read per interval, and only while someone listens.
const roleWatchInterval = 2 * time.Second

// roleWatch is the watch's state. streams counts open listen streams that asked
// for tools/list_changed; wake carries "a stream opened" to an idle watch;
// stale forces the next tick to reconcile even with an unchanged token (a
// families swap whose reconcile failed); reads counts the watch's own reads.
// last and lastErr are touched only by the watch goroutine.
type roleWatch struct {
	interval time.Duration
	mu       sync.Mutex
	streams  int
	wake     chan struct{}
	stale    atomic.Bool
	reads    atomic.Int64
	last     string
	lastErr  string
}

func (w *roleWatch) init(interval time.Duration) {
	w.interval = interval
	w.wake = make(chan struct{}, 1)
}

func (w *roleWatch) open() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.streams
}

func (w *roleWatch) markStale() { w.stale.Store(true) }

// listening counts req while its stream is open when it is a listen request
// that asked for tools/list_changed, and returns the release the caller runs
// when the stream ends.
func (w *roleWatch) listening(req mcp.Request) (release func()) {
	listen, ok := req.(*mcp.SubscriptionsListenRequest)
	if !ok || listen.Params == nil || listen.Params.Notifications == nil || !listen.Params.Notifications.ToolsListChanged {
		return func() {}
	}
	w.mu.Lock()
	w.streams++
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return func() {
		w.mu.Lock()
		w.streams--
		w.mu.Unlock()
	}
}

// startRoleWatch runs the watch for one listener and returns its stop, which
// cancels the watch and returns only after the goroutine has ended.
func (s *Server) startRoleWatch() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { s.log().Debug("tool face role watch stopped", "watch_reads", s.watch.reads.Load()) }()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.watch.wake:
			}
			s.watchWhileListening(ctx)
		}
	}()
	return func() { cancel(); <-done }
}

// watchWhileListening ticks until no listen stream is left or the face stops.
func (s *Server) watchWhileListening(ctx context.Context) {
	if s.watch.open() == 0 {
		return
	}
	reader := "role_revision"
	if s.opts.RoleRevision == nil {
		reader = "role"
	}
	s.log().Debug("tool face role watch ticking: a client listens for tool list changes",
		"streams", s.watch.open(), "interval_ms", s.watch.interval.Milliseconds(), "reader", reader)
	ticker := time.NewTicker(s.watch.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if s.watch.open() == 0 {
			s.log().Debug("tool face role watch idle: no client listens", "watch_reads", s.watch.reads.Load())
			return
		}
		s.watchTick(ctx)
	}
}

// watchTick makes one cheap read and reconciles only when it moved, when the
// last attempt failed, or when a families swap left the set stale.
func (s *Server) watchTick(ctx context.Context) {
	token, err := s.roleToken(ctx)
	s.watch.reads.Add(1)
	if err == nil {
		forced := s.watch.stale.Swap(false)
		if token == s.watch.last && !forced && s.watch.lastErr == "" {
			return
		}
		// A failure is retried on the next tick: lastErr is set below.
		err = s.reconcileTools(ctx, triggerWatch)
	}
	if ctx.Err() != nil {
		return // the face is stopping; a cancelled read is not a role failure
	}
	if err != nil {
		if cause := err.Error(); cause != s.watch.lastErr {
			s.watch.lastErr = cause
			s.logRoleUnavailable(triggerWatch, err)
		}
		return
	}
	if s.watch.lastErr != "" {
		s.log().Info("tool face role readable again", "receipt", true, "role", s.opts.Role, "trigger", triggerWatch,
			"previous_cause", s.watch.lastErr)
		s.watch.lastErr = ""
	}
	s.watch.last = token
}

// roleToken is the watch's cheap read: the revision token when the face was
// given a reader, otherwise the role's admitted subjects.
func (s *Server) roleToken(ctx context.Context) (string, error) {
	if s.opts.RoleRevision != nil {
		return s.opts.RoleRevision(ctx, s.opts.Role)
	}
	admitted, err := s.admitted(ctx, s.familiesNow().registry)
	if err != nil {
		return "", err
	}
	return strings.Join(admitted.Subjects(), ","), nil
}
