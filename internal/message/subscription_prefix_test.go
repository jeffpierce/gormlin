package message

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restOfBody is a request without the two parts compared on their own.
func restOfBody(t *testing.T, body []byte) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "input")
	delete(fields, "tools")
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// OpenAI reuses a prompt only up to the first byte that differs, so each
// request of a conversation must repeat the one before it and append. Two
// turns run through the real host with the agent's instructions, skills list,
// host line, sealed reasoning, tool results and a tool loaded mid-turn. The
// tool list is the one earlier part that changes: it grows when a tool is
// loaded and shrinks again at the next turn.
func TestSubscriptionRequestsOnlyAppend(t *testing.T) {
	r := newPrefixRig(t,
		prefixReply(0, "fs", `{"z":"1","a":"2"}`), prefixReply(1, "exec", `{}`), prefixReply(2, "tool_search", `{"query":"select:browser"}`),
		prefixReply(3, "browser", `{}`), prefixReply(4, "", ""), prefixReply(5, "fs", `{}`), prefixReply(6, "", ""))
	r.turn("First question")
	r.turn("Second question")
	bodies, wires := r.transport.sent(), r.wires()
	if len(wires) != 7 {
		t.Fatalf("requests = %d, want 7", len(wires))
	}
	toolsChange := map[int]string{3: "a tool was loaded", 5: "a new turn starts without it"}
	for i := 1; i < len(wires); i++ {
		if at := firstInputChange(wires[i-1], wires[i]); at != -1 {
			t.Errorf("request %d changed input item %d of request %d: %s", i, at, i-1, wires[i-1].Input[at])
		}
		if restOfBody(t, bodies[i-1]) != restOfBody(t, bodies[i]) {
			t.Errorf("request %d changed a setting of request %d", i, i-1)
		}
		why, expected := toolsChange[i]
		if changed := !bytes.Equal(wires[i-1].Tools, wires[i].Tools); changed != expected {
			t.Errorf("request %d tools changed=%v, want %v (%s)", i, changed, expected, why)
		}
	}
	if !strings.Contains(string(bodies[3]), "sealed-2") {
		t.Fatal("the fixture did not replay reasoning")
	}

	// The instructions open the input, so they are inside the reusable prefix.
	opening := wires[0].Input[:min(2, len(wires[0].Input))]
	if len(opening) != 2 || wires[0].Instructions != "" || !strings.Contains(string(opening[0]), "Keep the fixture rules.") ||
		!strings.Contains(string(opening[1]), "- alpha: first") {
		t.Errorf("the instructions do not open the input: instructions=%d bytes, input=%s", len(wires[0].Instructions), opening)
	}
	for _, item := range opening {
		if !strings.Contains(string(item), `"role":"developer"`) {
			t.Errorf("opening item is not a developer message: %s", item)
		}
	}

	// One opaque key for the conversation, in the body and in both headers.
	key := wires[0].PromptCacheKey
	if key == "" || len(key) > 64 || strings.Contains(key, string(r.id)) {
		t.Errorf("prompt cache key %q is missing, too long or names the conversation", key)
	}
	for i := range wires {
		if wires[i].PromptCacheKey != key {
			t.Errorf("request %d key = %q, want %q", i, wires[i].PromptCacheKey, key)
		}
		if session, thread := r.transport.headers[i].Get("session-id"), r.transport.headers[i].Get("thread-id"); session != key || thread != key {
			t.Errorf("request %d session-id = %q, thread-id = %q, want both %q", i, session, thread, key)
		}
	}
}

// The usage log keeps the cache reads and writes this route reports.
func TestSubscriptionCacheWritesReachTheUsageLog(t *testing.T) {
	r := newPrefixRig(t, prefixReply(0, "", ""))
	r.turn("Question")
	summary, err := r.usage.Summary(context.Background(), seam.UsageSummaryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got := summary.Totals.Counters
	if got.CacheReadTokens == nil || *got.CacheReadTokens != 1000 || got.CacheWriteTokens == nil || *got.CacheWriteTokens != 2500 {
		t.Fatalf("usage log lost the cache counts: %+v", got)
	}
	if !strings.Contains(r.logs.String(), `"cache_write_tokens":2500`) {
		t.Error("the dispatch log line does not carry the cache write count")
	}
}
