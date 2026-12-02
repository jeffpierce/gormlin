package dom

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type recordedLog struct {
	mu   sync.Mutex
	rows []slog.Record
}

func (r *recordedLog) Enabled(context.Context, slog.Level) bool { return true }
func (r *recordedLog) WithAttrs([]slog.Attr) slog.Handler      { return r }
func (r *recordedLog) WithGroup(string) slog.Handler           { return r }
func (r *recordedLog) Handle(_ context.Context, record slog.Record) error {
	r.mu.Lock()
	r.rows = append(r.rows, record)
	r.mu.Unlock()
	return nil
}

type timeoutReadError struct{}

func (timeoutReadError) Error() string         { return "native read timed out" }
func (timeoutReadError) ReadErrorCode() string { return "timeout" }

// A native timeout is the page's fault (WARN) only while the caller still had
// time; when the caller's own deadline ended the walk nothing broke (INFO).
func TestNativeTimeoutLevelFollowsWhoseDeadlineEnded(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, tc := range []struct {
		name      string
		expired   bool
		wantLevel slog.Level
		wantMsg   string
	}{
		{"read budget", false, slog.LevelWarn, "browser extraction refused"},
		{"caller deadline", true, slog.LevelInfo, "browser extraction stopped by its caller"},
	} {
		log := &recordedLog{}
		slog.SetDefault(slog.New(log))
		ctx := context.Background()
		if tc.expired {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Millisecond))
			defer cancel()
		}
		logExtractRefusal(ctx, "text", "", timeoutReadError{}, time.Now())
		if len(log.rows) != 1 || log.rows[0].Level != tc.wantLevel || log.rows[0].Message != tc.wantMsg {
			t.Fatalf("%s: got %+v, want one %s %q", tc.name, log.rows, tc.wantLevel, tc.wantMsg)
		}
	}
}
