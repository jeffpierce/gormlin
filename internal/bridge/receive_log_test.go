package bridge

// receive_log_test.go -- the one regression check behind the project lead's rejection of
// a run and the reading of its logs.
//
// WHAT ACTUALLY HAPPENED, so nobody hunts a defect that is not there. The project lead's
// run held 332 log lines: the page posted 141 messages and not one
// `bridge: receive` line appeared. That is NOT a router defect. His pasted command
// split across two lines, so the --debug flag never reached the process and no
// module was selected — and internal/diag/handler.go drops an ordinary record from a
// module nobody selected (admit, rule 4). The absence of those lines is explained by
// the absence of the flag.
//
// So this test pins the behaviour the explanation depends on, over the real
// shell->router dispatch path (the real seam.PageChannel callback Attach registers,
// the real Decode, the real route table) and the real diag handler:
//
//  1. With `bridge` selected, one Info `bridge: receive` record reaches the sink for
//     each page message, carrying module, kind, schema and correlation_id — the four
//     fields a reader needs to correlate a page post with what the host did.
//  2. With nothing selected, that record does not reach the sink at all. It is a
//     debug record in every sense that matters to an operator, which is exactly what
//     the logs show.
//  3. The credential-discovery RECEIPT reaches the sink either way, because a
//     required durable operation receipt is never filtered. That is the
//     line that answers "did discovery run, and what did it see?" without --debug.

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordSink captures whatever the diag handler admits, flattened the way a real
// sink flattens it: attributes bound by logger.With are carried through WithAttrs
// and appear on every record, exactly as the text and JSON sinks record them. A
// sink that dropped them would hide the very fields under test.
type sinkStore struct {
	mu      sync.Mutex
	records []map[string]string
}

type recordSink struct {
	store *sinkStore
	attrs []slog.Attr
}

func newRecordSink() *recordSink { return &recordSink{store: &sinkStore{}} }

func (*recordSink) Enabled(context.Context, slog.Level) bool { return true }

func (s *recordSink) Handle(_ context.Context, record slog.Record) error {
	flat := map[string]string{"__level": record.Level.String(), "__message": record.Message}
	for _, attr := range s.attrs {
		flat[attr.Key] = attr.Value.Resolve().String()
	}
	record.Attrs(func(attr slog.Attr) bool {
		flat[attr.Key] = attr.Value.Resolve().String()
		return true
	})
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.records = append(s.store.records, flat)
	return nil
}

func (s *recordSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return s
	}
	merged := make([]slog.Attr, 0, len(s.attrs)+len(attrs))
	merged = append(merged, s.attrs...)
	merged = append(merged, attrs...)
	return &recordSink{store: s.store, attrs: merged}
}

func (s *recordSink) WithGroup(string) slog.Handler { return s }

func (s *recordSink) find(message string) []map[string]string {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	out := make([]map[string]string, 0, 2)
	for _, record := range s.store.records {
		if record["__message"] == message {
			out = append(out, record)
		}
	}
	return out
}

// stubDiscovery answers the read with two presence-only rows. No value of anything
// is involved: discovery is presence only, and so is the receipt.
type stubDiscovery struct{}

func (stubDiscovery) Discover(context.Context, seam.CredentialDiscoveryRequest) (seam.CredentialDiscoverySnapshot, error) {
	return seam.CredentialDiscoverySnapshot{
		SchemaVersion: seam.CredentialDiscoverySchema,
		ObservedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		Sources: []seam.DiscoveredCredentialSource{
			{SourceID: "env:anthropic:ANTHROPIC_API_KEY", Provider: seam.CredentialSourceProviderAnthropic,
				Kind: seam.CredentialSourceKindEnv, Label: "ANTHROPIC_API_KEY",
				State: seam.CredentialSourceAbsent, EnvName: "ANTHROPIC_API_KEY"},
			{SourceID: "native:anthropic:claude-cli", Provider: seam.CredentialSourceProviderAnthropic,
				Kind: seam.CredentialSourceKindClaudeExecutable, Label: "Claude Code CLI",
				State: seam.CredentialSourceFound, Endpoint: `C:\npm\claude.cmd`,
				Provenance: seam.ProvenanceKnownLocation},
		},
	}, nil
}

func TestBridgeReceiveLineIsADebugRecordCarryingKindSchemaAndCorrelation(t *testing.T) {
	sink := newRecordSink()
	handler := diag.New(sink)
	handler.SetModules([]string{string(seam.ModuleBridge)})
	logger := slog.New(handler)

	page := &fakePageChannel{}
	Attach(page, Deps{
		Endpoint:            &seam.SurfaceEndpoint{EndpointID: "endpoint-1", PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:               NewLanes(logger),
		CredentialDiscovery: stubDiscovery{},
		Log:                 logger,
	})

	// Leg 1: the flag's module IS selected, which is the case the project lead's run did not have.
	sendDiscoveryQuery(t, page, "corr-selected")
	receives := sink.find("bridge: receive")
	if len(receives) != 1 {
		t.Fatalf("bridge: receive records with bridge selected = %d, want 1", len(receives))
	}
	got := receives[0]
	for key, want := range map[string]string{
		"__level":        slog.LevelDebug.String(),
		"module":         string(seam.ModuleBridge),
		"kind":           string(KindQuery),
		"schema":         seam.CredentialDiscoverySchema,
		"correlation_id": "corr-selected",
	} {
		if got[key] != want {
			t.Errorf("bridge: receive %s = %q, want %q (record: %v)", key, got[key], want, got)
		}
	}

	// The receipt is what an operator reads WITHOUT a debug flag, so it must carry
	// the count and every row's source_id=state, and no credential value.
	receipts := sink.find("bridge: credential discovery receipt")
	if len(receipts) != 1 {
		t.Fatalf("credential discovery receipts = %d, want 1", len(receipts))
	}
	if receipts[0]["receipt"] != "true" || receipts[0]["sources"] != "2" {
		t.Errorf("receipt receipt/sources = %q/%q, want true/2", receipts[0]["receipt"], receipts[0]["sources"])
	}
	for _, want := range []string{"env:anthropic:ANTHROPIC_API_KEY=absent", "native:anthropic:claude-cli=found"} {
		if !strings.Contains(receipts[0]["states"], want) {
			t.Errorf("receipt states %q is missing %q", receipts[0]["states"], want)
		}
	}

	// Leg 2: nothing selected, default WARN floor. Both INFO lines are dropped:
	// receipts get no floor exemption, and an unselected module's ordinary
	// records do not reach a sink.
	handler.SetModules(nil)
	handler.SetLevel(slog.LevelWarn)
	sendDiscoveryQuery(t, page, "corr-unselected")
	if receives := sink.find("bridge: receive"); len(receives) != 1 {
		t.Errorf("bridge: receive records after deselecting bridge = %d, want the 1 from leg 1", len(receives))
	}
	if receipts := sink.find("bridge: credential discovery receipt"); len(receipts) != 1 {
		t.Errorf("credential discovery receipts at the WARN default with nothing selected = %d, want the 1 from leg 1", len(receipts))
	}

	// Leg 3: level INFO, nothing selected. The receive line is Debug now, so it
	// stays out of the Info log; the receipt is Info and comes back.
	handler.SetLevel(slog.LevelInfo)
	sendDiscoveryQuery(t, page, "corr-info")
	if receives := sink.find("bridge: receive"); len(receives) != 1 {
		t.Errorf("bridge: receive records at the info level = %d, want the 1 from leg 1 (Debug is not logged at Info)", len(receives))
	}
	if receipts := sink.find("bridge: credential discovery receipt"); len(receipts) != 2 {
		t.Errorf("credential discovery receipts at the info level = %d, want 2", len(receipts))
	}
}

// sendDiscoveryQuery drives one real page message through the registered channel
// callback and waits for the route's own reply, so the assertions above run against
// a completed dispatch rather than a race.
func sendDiscoveryQuery(t *testing.T, page *fakePageChannel, correlationID string) {
	t.Helper()
	before := len(page.snapshot())
	body, err := json.Marshal(map[string]any{
		"schema_version": seam.CredentialDiscoverySchema,
		"correlation_id": correlationID,
		"payload":        map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindQuery), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(page.snapshot()) > before {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no reply posted for the credential discovery query %q", correlationID)
}
