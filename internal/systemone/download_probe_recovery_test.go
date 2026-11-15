package systemone

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

type downloadProbeDenyTransport struct{ calls atomic.Int32 }

func (d *downloadProbeDenyTransport) RoundTrip(*http.Request) (*http.Response, error) {
	d.calls.Add(1)
	return nil, errors.New("fixture denies all networking")
}

func TestDownloadProbeRecovery(t *testing.T) {
	for _, ready := range []bool{true, false} {
		// Install the deny transport before constructing the bound client.
		deny := &downloadProbeDenyTransport{}
		c := &Client{bound: true, base: "http://127.0.0.1:1", lifetime: context.Background(),
			http: &http.Client{Transport: deny}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			pull: &routing.DeciderPull{Model: routing.DecisionGPU.Model, State: routing.PullRunning},
			held: &heldStatus{at: time.Now().Add(-2 * statusFresh), status: routing.DeciderStatus{Model: routing.DecisionGPU.Model, Ready: ready, OllamaURL: "http://127.0.0.1:1"}}}
		got := c.Status(context.Background())
		c.refreshHeld("stale_read_raced_with_download_start")
		c.mu.Lock()
		probing := c.probing
		c.mu.Unlock()
		if probing != nil || deny.calls.Load() != 0 || got.Pull == nil || got.Pull.State != routing.PullRunning || got.Ready != ready {
			t.Fatalf("download read launched a probe or lost held progress: %+v", got)
		}
		c.mu.Lock()
		c.pull.State = routing.PullSuccess
		c.mu.Unlock()
		c.refreshHeld("download_ended")
		c.mu.Lock()
		done := c.probing
		c.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("post-download refresh did not finish")
			}
		}
		if deny.calls.Load() == 0 {
			t.Fatal("post-download refresh stayed suppressed")
		}
	}
}
