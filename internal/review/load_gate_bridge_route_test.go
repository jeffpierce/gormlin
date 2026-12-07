package review

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type bridgeReviewPage struct {
	mu      sync.Mutex
	handler func(string, json.RawMessage)
	posts   chan any
}

func (p *bridgeReviewPage) PostToPage(_ seam.ModuleName, _ string, payload any) error {
	p.posts <- payload
	return nil
}

func (p *bridgeReviewPage) OnPageMessage(handler func(string, json.RawMessage)) {
	p.mu.Lock()
	p.handler = handler
	p.mu.Unlock()
}

func (p *bridgeReviewPage) invoke(kind string, raw json.RawMessage) {
	p.mu.Lock()
	handler := p.handler
	p.mu.Unlock()
	handler(kind, raw)
}

func TestReviewRouteWaitsForHistoryInsteadOfReturningLoadingRefusal(t *testing.T) {
	// The route's waiter logs from its own goroutine while the test reads the
	// buffer, so the sink is locked.
	var logBuffer lockedLogBuffer
	log := slog.New(slog.NewTextHandler(&logBuffer, nil))
	store := &Store{book: newBook(lazyFixture(t, "", "proposed"), log), log: log}
	host, err := NewHostWithCoAuthors(context.Background(), store, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	release := make(chan struct{})
	loadStarted := make(chan struct{})
	loadDone := make(chan error, 1)
	go func() {
		loadDone <- store.book.gate.run(func() error {
			close(loadStarted)
			<-release
			return store.book.locked(func() error { return nil })
		})
	}()
	<-loadStarted

	page := &bridgeReviewPage{posts: make(chan any, 2)}
	lanes := bridge.NewLanes(log)
	bridge.Attach(page, bridge.Deps{Review: host,
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "p", HostID: "host"}, Lanes: lanes, Log: log})
	query, err := json.Marshal(seam.ReviewQuery{Action: seam.ReviewQueryList, RunID: "run1"})
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := json.Marshal(struct {
		SchemaVersion string          `json:"schema_version"`
		CorrelationID string          `json:"correlation_id"`
		Payload       json.RawMessage `json:"payload"`
	}{seam.SchemaReviewQuery, "review-load-route", query})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(bridge.KindQuery), envelope)
	command, err := json.Marshal(seam.ReviewCommand{Action: "not-a-review-action"})
	if err != nil {
		t.Fatal(err)
	}
	commandEnvelope, err := json.Marshal(struct {
		SchemaVersion string          `json:"schema_version"`
		CorrelationID string          `json:"correlation_id"`
		Payload       json.RawMessage `json:"payload"`
	}{seam.SchemaReviewCommand, "review-load-command", command})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(bridge.KindCommand), commandEnvelope)

	select {
	case payload := <-page.posts:
		wire, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			SchemaVersion string `json:"schema_version"`
			CorrelationID string `json:"correlation_id"`
			Payload       struct {
				CauseType  string `json:"cause_type"`
				Message    string `json:"message"`
				SchemaSeen string `json:"schema_version_seen"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(wire, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.CorrelationID != "review-load-command" || reply.Payload.SchemaSeen != seam.SchemaReviewCommand ||
			reply.Payload.CauseType != string(seam.RefusalStartupIncomplete) ||
			!strings.Contains(reply.Payload.Message, "Review history is still loading") {
			t.Fatalf("review command did not keep its loading refusal: %s", wire)
		}
	case <-time.After(2100 * time.Millisecond):
		t.Fatal("review command waited for history instead of refusing at the short bound")
	}
	close(release)
	if err := <-loadDone; err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-page.posts:
		wire, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			SchemaVersion string `json:"schema_version"`
			CorrelationID string `json:"correlation_id"`
			Payload       struct {
				Proposals []json.RawMessage `json:"proposals"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(wire, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.SchemaVersion != seam.SchemaReviewQuery || reply.CorrelationID != "review-load-route" || len(reply.Payload.Proposals) != 1 {
			t.Fatalf("route reply after load = %s", wire)
		}
		logs := logBuffer.String()
		if !strings.Contains(logs, "cause=review_history_load_in_progress") || !strings.Contains(logs, "receipt=true") || strings.Count(logs, "review request waited for load") != 1 {
			t.Fatalf("wait log must retain one cause receipt, got %s", logs)
		}
	case <-time.After(time.Second):
		t.Fatal("review route did not reply after load finished")
	}
}

// lockedLogBuffer is a log sink safe to read while handlers write to it.
type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
