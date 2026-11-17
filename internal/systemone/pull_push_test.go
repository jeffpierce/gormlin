package systemone

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type scopedPush struct {
	topic seam.StateTopic
	scope string
}

type scopeSink struct {
	mu     sync.Mutex
	pushes []scopedPush
}

func (s *scopeSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushes = append(s.pushes, scopedPush{topic, scope})
}

// counts is how many routing.auto pushes carried each scope.
func (s *scopeSink) counts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, push := range s.pushes {
		if push.topic == seam.StateTopicRoutingAuto {
			out[push.scope]++
		}
	}
	return out
}

// pullServer answers /api/pull with lines of progress and then last, and
// /api/tags with the pinned digest; every other path is not found.
func pullServer(t *testing.T, lines int, last string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/pull":
			var body strings.Builder
			for i := 1; i <= lines; i++ {
				fmt.Fprintf(&body, `{"status":"pulling d1","digest":"sha256:d1","total":%d,"completed":%d}`+"\n", lines, i)
			}
			_, _ = io.WriteString(w, body.String()+last+"\n")
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"`+routing.DecisionGPU.Model+`","model":"`+routing.DecisionGPU.Model+`","digest":"sha256:`+pinnedHex+`"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// A download pushes routing.auto: its progress, scoped by the download's id and
// coalesced to one push per pullProgressPush, and its end on the status scope,
// whether it finished or failed.
func TestDownloadPushesProgressAndEveryEnd(t *testing.T) {
	for _, tc := range []struct{ name, last string }{
		{"finished", `{"status":"success"}`},
		{"failed", `{"error":"disk full"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := pullServer(t, 40, tc.last)
			owner := &Client{}
			sink := &scopeSink{}
			owner.SetStateChangeSink(sink)
			const id = "pull-1"
			c := &Client{bound: true, owner: owner, base: server.URL, digest: "sha256:" + pinnedHex, lifetime: context.Background(),
				http: server.Client(), log: slog.New(slog.NewTextHandler(io.Discard, nil)),
				pull: &routing.DeciderPull{PullID: id, Model: routing.DecisionGPU.Model, State: routing.PullRunning}}
			owner.activePull = c
			c.runPull(id, routing.DecisionGPU)
			if got := sink.counts()[seam.StateScopeGlobal]; got != 1 {
				t.Fatalf("end pushes = %d, want 1 at once: %v", got, sink.counts())
			}
			c.mu.Lock()
			probing, state := c.probing, c.pull.State
			c.mu.Unlock()
			if probing != nil {
				<-probing
			}
			if want := map[string]string{"finished": routing.PullSuccess, "failed": routing.PullFailed}[tc.name]; state != want {
				t.Fatalf("download state = %s, want %s", state, want)
			}
			time.Sleep(pullProgressPush + 150*time.Millisecond)
			if got := sink.counts()[id]; got != 1 {
				t.Fatalf("progress pushes for %d lines = %d, want 1 (coalesced): %v", 40, got, sink.counts())
			}
		})
	}
}
