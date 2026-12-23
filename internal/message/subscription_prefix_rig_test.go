package message

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// The subscription prefix rig runs whole turns through the real host: the
// conversation store, the working-turn journal, the usage ledger, deferred
// tool loading and the subscription adapter. Only the HTTP transport is a
// script, and it keeps each request's body and headers.

const prefixBinding = seam.OpaqueID("mb-subscription-prefix")

type prefixCredential struct{ witnessHTTPHandle }

func (prefixCredential) AuthClass() seam.AuthClass { return seam.AuthClassSubscriptionOAuth }

type prefixResolver struct{ witnessResolver }

func (prefixResolver) Resolve(context.Context) (seam.CredentialHandle, error) {
	return prefixCredential{}, nil
}

type prefixTransport struct {
	mu      sync.Mutex
	bodies  [][]byte
	headers []http.Header
	script  []string
}

func (t *prefixTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(t.bodies)
	t.bodies, t.headers = append(t.bodies, body), append(t.headers, req.Header.Clone())
	if n >= len(t.script) {
		return nil, fmt.Errorf("unscripted request %d", n)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(t.script[n]))}, nil
}

// prefixReply is one completed response: a sealed reasoning item, then a tool
// call or the final text.
func prefixReply(n int, tool, arguments string) string {
	output := fmt.Sprintf(`{"id":"rs_%d","type":"reasoning","summary":[],"encrypted_content":"sealed-%d"},`, n, n)
	if tool != "" {
		output += fmt.Sprintf(`{"type":"function_call","namespace":"gormlin","name":%q,"call_id":"call_%d","arguments":%q}`, tool, n, arguments)
	} else {
		output += fmt.Sprintf(`{"id":"msg_%d","type":"message","content":[{"type":"output_text","text":"Finished %d."}]}`, n, n)
	}
	return `data: {"type":"response.completed","response":{"status":"completed","output":[` + output + `],"usage":{"input_tokens":4000,` +
		`"output_tokens":20,"total_tokens":4020,"input_tokens_details":{"cached_tokens":1000,"cache_write_tokens":2500}}}}` + "\n\n"
}

func (t *prefixTransport) sent() [][]byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([][]byte(nil), t.bodies...)
}

type prefixAgent struct{ instructions string }

func (a prefixAgent) ResolveStandingAgent(_ context.Context, _ seam.ConfigRevision, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return &seam.StandingAgentDefinition{StandingAgentID: id, Revision: 1, DisplayName: "Fixture", Enabled: true, Instructions: a.instructions, Standing: true}, nil
}

func (prefixAgent) ResolveStandingAgentBinding(context.Context, seam.ConfigRevision, seam.OpaqueID) (seam.BindingCoordinate, error) {
	return seam.BindingCoordinate{}, nil
}

type prefixRig struct {
	t         *testing.T
	authority *Authority
	store     *conversation.Store
	endpoint  seam.SurfaceEndpoint
	id        seam.OpaqueID
	binding   seam.BindingCoordinate
	transport *prefixTransport
	usage     *usage.Store
	logs      *syncBuffer
	done      chan seam.OpaqueID
}

func newPrefixRig(t *testing.T, script ...string) *prefixRig {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	r := &prefixRig{t: t, transport: &prefixTransport{script: script}, logs: &syncBuffer{}, done: make(chan seam.OpaqueID, 1)}
	log := slog.New(slog.NewJSONHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h, err := homestest.Open(t, root, log)
	if err != nil {
		t.Fatal(err)
	}
	r.store, r.usage = conversation.NewStore(h, log), usage.NewStore(h, log)
	if err := r.store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if r.endpoint, err = r.store.OpenEndpoint(ctx, "subscription-prefix-test"); err != nil {
		t.Fatal(err)
	}
	created, err := r.store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}, Title: "Private title"})
	if err != nil {
		t.Fatal(err)
	}
	r.id = created.Conversation.ConversationID
	r.binding = seam.BindingCoordinate{ModelBindingID: prefixBinding, AccountID: "account", RouteInstanceID: "subscription", RouteGeneration: 1,
		RouteTypeID: openai.SubscriptionRouteType, VendorModelID: "gpt-6.3-astra", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := openai.NewSubscriptionAdapter(r.binding, "https://api.openai.com", &http.Client{Transport: r.transport}, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	for _, name := range []string{"exec", "fs", "palace", "browser", "schedule"} {
		registry.Register(tools.ToolDefinition{Name: name, Description: "Use " + name + ".", InputSchema: json.RawMessage(`{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"string"}}}`)},
			func(_ context.Context, call tools.ToolCall) (string, error) { return "result of " + call.ID, nil })
	}
	r.authority = New(Config{
		Adapters:  map[seam.OpaqueID]seam.ProviderAdapter{prefixBinding: adapter},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{prefixBinding: prefixResolver{}},
		Catalog:   Catalog{prefixBinding: r.binding}, Store: r.store, Journal: r.store, LiveControls: r.store, UsageStore: r.usage,
		UsageMetadata: map[seam.OpaqueID]seam.UsageBindingMetadata{prefixBinding: {VendorID: "openai", BillingLaneID: "lane", IntendedClass: "subscription"}},
		Classifier:    fakeClassifier{}, Tools: registry, StandingAgents: prefixAgent{"Keep the fixture rules."},
		ReadSkillCatalog: func(context.Context, seam.ConfigRevision) (*seam.SkillCatalog, error) {
			return &seam.SkillCatalog{Skills: []seam.SkillDefinition{{Name: "beta", Description: "second"}, {Name: "alpha", Description: "first"}}}, nil
		},
		ConfigRevision: seam.ConfigRevisionInt(1), Logger: log, OnTerminal: func(id seam.OpaqueID) { r.done <- id },
	})
	t.Cleanup(r.authority.Close)
	return r
}

// turn submits one message the way the window does and waits for its end.
func (r *prefixRig) turn(text string) {
	r.t.Helper()
	ctx := context.Background()
	at, err := r.store.CurrentSendAttachment(ctx, r.endpoint, r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	before := len(r.transport.sent())
	if _, err := r.authority.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: at, ItemID: seam.NewOpaqueID(),
		Content: seam.TextContent(text), Mode: "accumulate", FallbackBinding: &r.binding}); err != nil {
		r.t.Fatalf("submit: %v\n%s", err, r.logs.String())
	}
	waitTerminal(r.t, r.done)
	if len(r.transport.sent()) == before || r.authority.Counts()[seam.OutcomeCompleted] == 0 {
		r.t.Fatalf("turn did not complete: %+v\n%s", r.authority.Counts(), r.logs.String())
	}
}

type prefixWire struct {
	Tools          json.RawMessage   `json:"tools"`
	Instructions   string            `json:"instructions"`
	Input          []json.RawMessage `json:"input"`
	PromptCacheKey string            `json:"prompt_cache_key"`
}

func (r *prefixRig) wires() []prefixWire {
	r.t.Helper()
	bodies := r.transport.sent()
	out := make([]prefixWire, len(bodies))
	for i, body := range bodies {
		if err := json.Unmarshal(body, &out[i]); err != nil {
			r.t.Fatal(err)
		}
	}
	return out
}

// firstInputChange is the index of the first input item of before that after
// does not repeat byte for byte, or -1 when after only appends.
func firstInputChange(before, after prefixWire) int {
	for i, item := range before.Input {
		if i >= len(after.Input) || !bytes.Equal(item, after.Input[i]) {
			return i
		}
	}
	return -1
}
