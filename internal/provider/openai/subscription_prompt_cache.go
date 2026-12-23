package openai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI reuses a prompt only up to the first byte that changed, reading tools
// first and then input in order. So the subscription request opens with the
// text that stays the same (agent instructions, stable host context), then the
// conversation, and closes with the host text that changes from turn to turn.
// The closing message is after the last cache boundary (a user message or tool
// result), so it is sent uncached and never displaces the history before it.

// subscriptionHostContext returns the host text for the opening and the
// closing developer message.
func subscriptionHostContext(req seam.DispatchRequest) (opening, closing string) {
	opening, closing = provider.SplitHostContextInstructions(req)
	if req.History.Recovery == nil || req.History.Recovery.Text == "" {
		return opening, closing
	}
	target := &closing
	if req.Purpose != "" {
		target = &opening
	}
	if *target != "" {
		*target += "\n\n"
	}
	*target += req.History.Recovery.Text
	return opening, closing
}

// promptCacheKey is one conversation's stable, opaque prompt_cache_key: 32 hex
// characters of a digest of the conversation id, so it carries no name, path
// or text. A request with no conversation gets none, and Dispatch refuses it.
func promptCacheKey(conversation seam.OpaqueID) string {
	if conversation == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("gormlin.prompt_cache_key.v1\x00" + string(conversation)))
	return hex.EncodeToString(sum[:16])
}

// setSessionHeaders names the conversation in the two headers OpenAI's own Codex
// sends (codex-rs/codex-api/src/requests/headers.rs). They are not documented
// for this route. In a live probe on 2026-12-22 (gpt-6.3-astra, a loop that only
// appends) 0% of input was read from cache with developer messages and
// prompt_cache_key alone, and 96% once both headers were added.
func setSessionHeaders(header http.Header, conversation seam.OpaqueID) {
	id := promptCacheKey(conversation)
	header.Set("session-id", id)
	header.Set("thread-id", id)
}

// promptLayout logs what decides cache reuse, so a request that reads no cache
// can be compared with the one before it: a digest that differs names the part
// that changed. Sizes and digests only, never text.
func (o *dispatchObs) promptLayout(ctx context.Context, body []byte) {
	if o == nil {
		return
	}
	var wire struct {
		Tools          json.RawMessage   `json:"tools"`
		Input          []json.RawMessage `json:"input"`
		PromptCacheKey string            `json:"prompt_cache_key"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		o.log.WarnContext(ctx, "openai subscription prompt layout unreadable", "cause", err.Error(), "effect", "the request is sent; its cache layout is not logged")
		return
	}
	opening := 0
	for opening < len(wire.Input) && developerItem(wire.Input[opening]) {
		opening++
	}
	closing := len(wire.Input)
	for closing > opening && developerItem(wire.Input[closing-1]) {
		closing--
	}
	openingBytes, openingDigest := itemsDigest(wire.Input[:opening])
	closingBytes, _ := itemsDigest(wire.Input[closing:])
	_, toolsDigest := itemsDigest([]json.RawMessage{wire.Tools})
	o.log.InfoContext(ctx, "openai subscription prompt layout", "receipt", true, "decision_point", "request_encoding",
		"tools_bytes", len(wire.Tools), "tools_sha256", toolsDigest, "opening_items", opening, "opening_bytes", openingBytes, "opening_sha256", openingDigest,
		"conversation_items", closing-opening, "changing_bytes", closingBytes)
	o.log.DebugContext(ctx, "openai subscription prompt cache key", "decision_point", "request_encoding", "prompt_cache_key", wire.PromptCacheKey)
}

func developerItem(raw json.RawMessage) bool {
	var item struct {
		Role string `json:"role"`
	}
	return json.Unmarshal(raw, &item) == nil && item.Role == "developer"
}

func itemsDigest(items []json.RawMessage) (size int, digest string) {
	hash := sha256.New()
	for _, item := range items {
		size += len(item)
		_, _ = hash.Write(item)
	}
	return size, hex.EncodeToString(hash.Sum(nil)[:8])
}
