package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

func sendKind(t *testing.T, deps Deps, kind Kind, schema string, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": schema, "correlation_id": "corr-" + schema, "payload": payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(kind), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no reply posted for %s", schema)
	return postedMessage{}
}

func sendCommand(t *testing.T, deps Deps, schema string, payload map[string]any) postedMessage {
	t.Helper()
	return sendKind(t, deps, KindCommand, schema, payload)
}

func sendQuery(t *testing.T, deps Deps, schema string, payload map[string]any) postedMessage {
	t.Helper()
	return sendKind(t, deps, KindQuery, schema, payload)
}

func replyInner(t *testing.T, post postedMessage) any {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("payload type = %T (a refusal, not a reply): %+v", post.payload, post.payload)
	}
	return outer.Inner
}

func refusal(t *testing.T, post postedMessage) BridgeErrorPayload {
	t.Helper()
	outer, ok := post.payload.(errorPayload)
	if !ok {
		t.Fatalf("payload type = %T, want a bridge error reply", post.payload)
	}
	return outer.Payload
}
