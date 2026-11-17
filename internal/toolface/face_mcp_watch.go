// Gormlin-native; nothing ported.
//
// face_mcp_watch.go tells a listening client about a role edit without waiting
// for that client to send a request. While at least one client holds a
// subscriptions/listen stream that asked for tools/list_changed, the watch
// subscribes to the role's change source (RoleChangesFunc: the Palace raises it
// after every agents-database write), reads the role revision token once, and
// then reads again only when that source is raised, when a families swap left
// the set stale (markStale), or when a retry falls due after a failed read or
// reconcile. Only when the token moves does it read the role and reconcile the
// tool set, which sends the notification when the set changed. A face given no
// revision reader compares the role's admitted set instead. No clock drives the
// watch: its one timer is the retry, armed only while a failure is outstanding.
// While no such stream is open it holds no subscription and reads nothing. Stop
// ends it and waits for it, so it never outlives its listener.
package toolface

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// A failed read or reconcile is retried after roleRetryFirst, doubling up to
// roleRetryMax while it keeps failing; a role edit or a stale set still reads
// at once.
const (
	roleRetryFirst = 2 * time.Second
	roleRetryMax   = time.Minute
)

// roleWatch is the watch's state. streams counts open listen streams that asked
// for tools/list_changed; wake carries "a stream opened or closed, or the set
// went stale" to the watch; stale forces the next read to reconcile even with
// an unchanged token (a families swap whose reconcile failed); reads counts the
// watch's completed reads. retry, last and lastErr are touched only by the
// watch goroutine.
type roleWatch struct {
	retry   statewatch.Backoff
	mu      sync.Mutex
	streams int
	wake    chan struct{}
	stale   atomic.Bool
	reads   atomic.Int64
	last    string
	lastErr string
}

func (w *roleWatch) init() {
	w.retry = statewatch.Backoff{First: roleRetryFirst, Max: roleRetryMax}
	w.wake = make(chan struct{}, 1)
}

func (w *roleWatch) open() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.streams
}

func (w *roleWatch) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *roleWatch) markStale() { w.stale.Store(true); w.poke() }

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
	w.poke()
	return func() {
		w.mu.Lock()
		w.streams--
		w.mu.Unlock()
		w.poke()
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

// watchWhileListening waits on the role's change source until no listen stream
// is left or the face stops.
func (s *Server) watchWhileListening(ctx context.Context) {
	if s.watch.open() == 0 {
		return
	}
	changes := s.roleChanges()
	defer changes.Close()
	reader := "role_revision"
	if s.opts.RoleRevision == nil {
		reader = "role"
	}
	s.log().Debug("tool face role watch waiting for role changes: a client listens for tool list changes",
		"streams", s.watch.open(), "reader", reader, "change_source", changes != nil)
	var retry statewatch.Alarm
	defer retry.Stop()
	read := func(why string) {
		retry.Stop()
		if s.watchRead(ctx, why) {
			s.watch.retry.Reset()
			return
		}
		if ctx.Err() == nil {
			after := s.watch.retry.Next()
			retry.After(after)
			s.log().Debug("tool face role watch retry armed", "why", why, "after_ms", after.Milliseconds(), "cause", s.watch.lastErr)
		}
	}
	read("listener_connected")
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes.C():
			read("role_store_written")
		case <-retry.C():
			retry.Fired()
			read("retry")
		case <-s.watch.wake:
			if s.watch.open() == 0 {
				s.log().Debug("tool face role watch idle: no client listens", "watch_reads", s.watch.reads.Load())
				return
			}
			if s.watch.stale.Load() {
				read("tool_set_stale")
			}
		}
	}
}

// roleChanges subscribes to this face's role change source; nil when the face
// was given none or its role cannot change by an edit.
func (s *Server) roleChanges() *statewatch.Signal {
	if s.opts.RoleChanges == nil {
		return nil
	}
	return s.opts.RoleChanges(s.opts.Role)
}

// watchRead makes one cheap read and reconciles only when it moved, when the
// last attempt failed, or when a families swap left the set stale. It reports
// false when the read or the reconcile failed, which arms a retry.
func (s *Server) watchRead(ctx context.Context, why string) bool {
	defer s.watch.reads.Add(1)
	token, err := s.roleToken(ctx)
	if err == nil {
		forced := s.watch.stale.Swap(false)
		if token == s.watch.last && !forced && s.watch.lastErr == "" {
			s.log().Debug("tool face role watch read: unchanged", "why", why, "reader_token_moved", false)
			return true
		}
		// A failure is retried: lastErr is set below, which forces the reconcile.
		err = s.reconcileTools(ctx, triggerWatch)
	}
	if ctx.Err() != nil {
		return false // the face is stopping; a cancelled read is not a role failure
	}
	if err != nil {
		if cause := err.Error(); cause != s.watch.lastErr {
			s.watch.lastErr = cause
			s.logRoleUnavailable(triggerWatch, err)
		}
		return false
	}
	if s.watch.lastErr != "" {
		s.log().Info("tool face role readable again", "receipt", true, "role", s.opts.Role, "trigger", triggerWatch,
			"previous_cause", s.watch.lastErr)
		s.watch.lastErr = ""
	}
	s.log().Debug("tool face role watch read: reconciled", "why", why, "reader_token_moved", token != s.watch.last)
	s.watch.last = token
	return true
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
