package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordedNotStored404 is OpenAI's answer on 2026-12-01 13:23:59 PT
// (req_d8d12b39afc54001819b33a888540856, gpt-6.2-sol, store=false) to a
// replayed image_generation_call; %s is the item id it named.
const recordedNotStored404 = `{"error":{"message":"Item with id '%s' not found. Items are not persisted when ` +
	"`store`" + ` is set to false. Try again with ` + "`store`" + ` set to true, or remove this item from your input.","type":"invalid_request_error","param":"input","code":null}}`

// A 404 naming an item replayed from the chat's history: the log line and the
// typed cause carry OpenAI's own sentence and the item, and the very next
// request leaves that item out, so the chat is not stuck on its own history.
func TestReplayedItem404IsNamedAndLeftOutOfTheNextRequest(t *testing.T) {
	const item = "rs_fixture0123456789abcdef"
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.Header().Set("x-request-id", "req_fixture")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, strings.Replace(recordedNotStored404, "%s", item, 1))
	}))
	defer server.Close()
	binding := imageBinding()
	binding.AccountID = "account-replayed-item-404"
	var logs bytes.Buffer
	adapter := &Adapter{binding: binding, base: server.URL, client: server.Client(),
		log: slog.New(slog.NewTextHandler(&logs, nil))}
	reasoning := seam.ContentBlock{Type: seam.ContentBlockReasoning, ProviderItemID: item,
		ProviderPart: &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1, Binding: binding, Signature: "sealed"}}
	req := seam.DispatchRequest{Binding: binding, Credential: testCredential{},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw a cat"),
			Response: &seam.Content{Blocks: []seam.ContentBlock{reasoning, {Type: seam.ContentBlockText, Text: "Here."}}}}}},
		Command: seam.SendCommand{Input: seam.TextContent("what is in it?"), ModelBindingID: binding.ModelBindingID, Stream: true}}

	_, err := adapter.Dispatch(context.Background(), req, &recordingSink{})
	var rejected *HTTPError
	if !errors.As(err, &rejected) || rejected.ReplayedHistoryItemRejected() != item {
		t.Fatalf("rejection does not name the replayed item: %v", err)
	}
	cause := rejected.DispatchCause()
	wantMessage := "provider_message=Item with id '" + item + "' not found. Items are not persisted when `store` is set to false."
	if cause.Reason != ReasonReplayedItemRejected || cause.Source != "provider.openai" || cause.ProviderStatus != "404" ||
		!strings.HasPrefix(cause.CauseChain[len(cause.CauseChain)-1], wantMessage) {
		t.Fatalf("typed cause: %+v", cause)
	}
	if line := logs.String(); !strings.Contains(line, "level=WARN") || !strings.Contains(line, `msg="openai request rejected"`) ||
		!strings.Contains(line, "replayed_item="+item) || !strings.Contains(line, "Items are not persisted when `store` is set to false") {
		t.Fatalf("rejection log lacks the vendor message: %s", line)
	}
	if !strings.Contains(bodies[0], item) {
		t.Fatalf("first request did not replay the item: %s", bodies[0])
	}

	logs.Reset()
	_, _ = adapter.Dispatch(context.Background(), req, &recordingSink{})
	if len(bodies) != 2 || strings.Contains(bodies[1], item) || !strings.Contains(logs.String(), "omitted_by_reason.provider_rejected_item=1") {
		t.Fatalf("next request still carries the refused item (or does not say it left it out): %s\n%s", bodies[len(bodies)-1], logs.String())
	}
}

// The vendor sentence is kept, but nothing that can echo the request is:
// free-text quotes become their size, key- and base64-shaped runs go, and the
// line is bounded.
func TestVendorMessageRedaction(t *testing.T) {
	in := "Invalid value: 'my secret prompt text'. Expected 'input[3].content' near " +
		"sk-proj-ABCDEFGHIJKLMNOP and " + strings.Repeat("QUJD", 40) + "\n next line"
	got := redactVendorMessage(in)
	for _, gone := range []string{"my secret prompt", "ABCDEFGHIJKLMNOP", "QUJDQUJD", "\n"} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q kept %q", got, gone)
		}
	}
	for _, kept := range []string{"Invalid value: '<21 bytes>'", "'input[3].content'", "sk-<redacted>", "<160 chars>", "next line"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%q lost %q", got, kept)
		}
	}
	if long := redactVendorMessage(strings.Repeat("word ", 200)); len(long) > maxVendorMessageBytes+len("…") {
		t.Fatalf("unbounded: %d bytes", len(long))
	}
}
