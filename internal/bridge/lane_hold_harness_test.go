package bridge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/systemone"
)

// slowTagsOllama is the local Ollama of the 2026-11-13 witness: /api/tags took
// 1.0-1.7 s while the account routes were listed, /api/ps and /api/version
// answered at once, and no decision model was loaded yet.
type slowTagsOllama struct {
	tagsDelay time.Duration
	tags      atomic.Int32
}

func (o *slowTagsOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/version":
		_, _ = io.WriteString(w, `{"version":"0.40.16"}`)
	case "/api/ps":
		_, _ = io.WriteString(w, `{"models":[]}`)
	case "/api/tags":
		o.tags.Add(1)
		time.Sleep(o.tagsDelay)
		_, _ = io.WriteString(w, `{"models":[{"name":"`+routing.DecisionGPU.Model+`","model":"`+routing.DecisionGPU.Model+
			`","digest":"`+routing.DecisionModelDigest+`"}]}`)
	default:
		http.NotFound(w, r)
	}
}

// memorySection is a settings.json section held in memory.
type memorySection struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memorySection) Read(section string, v any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.data[section]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

func (m *memorySection) Write(section string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	m.data[section] = raw
	return nil
}

// listedInventory is an account route whose model list is already retained.
type listedInventory struct{}

func (listedInventory) AutoRoute(_ context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, error) {
	return routing.AutoRoute{Route: choice, ObservationID: "obs-1", Listed: true}, nil
}

func (inventory listedInventory) ListRoute(ctx context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, error) {
	return inventory.AutoRoute(ctx, choice)
}

type countsNow struct{}

func (countsNow) GlobalWorkCounts(context.Context) (seam.GlobalWorkCounts, error) {
	return seam.GlobalWorkCounts{AsOf: time.Now(), Scope: "host", Completeness: "complete"}, nil
}

// timedChannel records when the reply for each correlation id was posted.
type timedChannel struct {
	mu      sync.Mutex
	handler func(kind string, raw json.RawMessage)
	posted  map[string]time.Time
}

func (c *timedChannel) PostToPage(_ seam.ModuleName, _ string, payload any) error {
	if out, ok := payload.(outboundPayload); ok {
		c.mu.Lock()
		if c.posted == nil {
			c.posted = map[string]time.Time{}
		}
		c.posted[out.CorrelationID] = time.Now()
		c.mu.Unlock()
	}
	return nil
}

func (c *timedChannel) OnPageMessage(handler func(kind string, raw json.RawMessage)) {
	c.handler = handler
}

func (c *timedChannel) waitPosted(t *testing.T, corr string, limit time.Duration) time.Time {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		at, ok := c.posted[corr]
		c.mu.Unlock()
		if ok {
			return at
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no reply for %s within %s", corr, limit)
	return time.Time{}
}

func autoChoice() seam.RouteModelIntent {
	return seam.RouteModelIntent{PoolID: seam.AutoPoolID, AccountID: "account-1", RouteInstanceID: "route-1",
		RouteTypeID: "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY", CredentialReference: "credential-1", BillingLaneID: "lane-1",
		ExecutionMode: seam.ExecutionModeOrdinary}
}

// The Chat menu reads Auto once per account route whenever its model list or the
// configuration moves. Each read used to probe the decision model on the local
// Ollama (three /api/tags reads) on the one diagnostic drainer, so a global
// work poll queued behind four Auto reads waited for twelve slow /api/tags
// calls. The read must be answered from the status the host already holds.
func TestAutoReadsDoNotHoldAQueuedReadBehindTheDecisionModelProbe(t *testing.T) {
	ollama := &slowTagsOllama{tagsDelay: 300 * time.Millisecond}
	server := httptest.NewServer(ollama)
	defer server.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	decider := systemone.New(systemone.Config{BaseURL: server.URL, Log: log})
	pools := routing.NewPools(routing.NewStore(&memorySection{}, log), routing.NewAutoSource(listedInventory{}, nil, log), decider)
	ch := &timedChannel{}
	Attach(ch, Deps{RoutePools: pools, GlobalWork: countsNow{}, Lanes: lanes, Log: log})
	choice := autoChoice()
	burst := func(round string) time.Duration {
		for i, route := range []string{"route-1", "route-2", "route-3", "route-4"} {
			intent := choice
			intent.RouteInstanceID = seam.OpaqueID(route)
			corr := round + "-auto-" + string(rune('a'+i))
			ch.handler("query", rawEnvelope(t, routing.SchemaPools, corr, routing.PoolsRequest{Action: routing.PoolsAuto, RouteModel: &intent}))
		}
		sent := time.Now()
		ch.handler("query", rawEnvelope(t, SchemaGlobalWork, round+"-global-work", struct{}{}))
		answered := ch.waitPosted(t, round+"-global-work", 20*time.Second)
		return answered.Sub(sent)
	}
	cold := burst("cold")
	warm := burst("warm")
	t.Logf("global work answered %s after a cold burst of four Auto reads, %s after a warm one; /api/tags reads: %d",
		cold.Round(time.Millisecond), warm.Round(time.Millisecond), ollama.tags.Load())
	// One probe (one /api/tags) may run while the host holds no status yet.
	if cold > 2*ollama.tagsDelay {
		t.Errorf("cold: global work waited %s behind the Auto reads; want at most one probe (%s)", cold, ollama.tagsDelay)
	}
	if warm > ollama.tagsDelay/2 {
		t.Errorf("warm: global work waited %s behind the Auto reads; want an answer from the held status", warm)
	}
}
