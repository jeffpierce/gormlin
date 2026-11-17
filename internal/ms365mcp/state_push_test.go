package ms365mcp

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingSink struct {
	mu     sync.Mutex
	scopes map[seam.StateTopic][]string
}

func (s *recordingSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scopes == nil {
		s.scopes = map[seam.StateTopic][]string{}
	}
	s.scopes[topic] = append(s.scopes[topic], scope)
}

func (s *recordingSink) count(topic seam.StateTopic) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.scopes[topic])
}

// A settled sign-in (signed in, failed or cancelled) pushes ms365 once on the
// global scope; a late completion of a replaced or cancelled attempt pushes
// nothing. Publication is exercised directly: no process or credential exists.
func TestSignInSettledPushesMS365(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		res   childResult
		state string
	}{
		{"signed in", context.Background(), childResult{stdout: `{"success":true,"userData":{"userPrincipalName":"someone"}}`}, "signed_in"},
		{"failed", context.Background(), childResult{exit: 1, stderr: "browser closed"}, "signed_out"},
		{"cancelled", cancelled, childResult{}, "signed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := &recordingSink{}
			_, attempt := context.WithCancel(context.Background())
			defer attempt()
			m := &Manager{log: quiet, signInID: 2, cancelIn: attempt, state: "signing_in"}
			m.SetStateChangeSink(sink)
			m.publishSignIn(tc.ctx, 1, "replaced", tc.res)
			if got := sink.count(seam.StateTopicMS365); got != 0 || m.state != "signing_in" {
				t.Fatalf("a replaced attempt's completion pushed %d times, state %q", got, m.state)
			}
			m.publishSignIn(tc.ctx, 2, "current", tc.res)
			if got := sink.count(seam.StateTopicMS365); got != 1 || m.state != tc.state {
				t.Fatalf("settled sign-in pushed %d times (want 1), state %q (want %q)", got, m.state, tc.state)
			}
			if scope := sink.scopes[seam.StateTopicMS365][0]; scope != seam.StateScopeGlobal {
				t.Fatalf("ms365 push scope = %q, want the global scope", scope)
			}
			m.publishSignIn(tc.ctx, 2, "duplicate", tc.res)
			if got := sink.count(seam.StateTopicMS365); got != 1 {
				t.Fatalf("a duplicate completion pushed again: %d", got)
			}
		})
	}
}
