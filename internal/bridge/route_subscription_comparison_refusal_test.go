package bridge

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
)

func TestSubscriptionChargeRefusalShowsSafeCauseWithoutPath(t *testing.T) {
	page := &fakePageChannel{}
	r := &Router{ch: page, log: slog.Default()}
	err := &subscriptioncomparison.UsageLogRefusalError{Cause: errors.New("usage log usage/2026-11.jsonl: sharing violation"), MayHaveLanded: true}
	env := Envelope{Kind: KindCommand, SchemaVersion: seam.SchemaSubscriptionChargeRecord, CorrelationID: "charge-1"}
	r.replyTypedError(env, err, seam.CodeRouteUnavailable, subscriptionChargeFailureMessage(err), slog.Default())
	posts := page.snapshot()
	if len(posts) != 1 {
		t.Fatalf("posted %d messages", len(posts))
	}
	raw, marshalErr := json.Marshal(posts[0].payload)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var reply struct {
		Payload struct {
			Message string `json:"message"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply.Payload.Message, "in use by another program") || !strings.Contains(reply.Payload.Message, "Retrying is safe") {
		t.Fatalf("operator message=%q", reply.Payload.Message)
	}
	if !strings.Contains(reply.Payload.Message, "Could not confirm saved") || strings.Contains(reply.Payload.Message, "Not saved") {
		t.Fatalf("uncertain write was described as definite loss: %q", reply.Payload.Message)
	}
	if strings.Contains(reply.Payload.Message, "usage/2026-11.jsonl") || strings.Contains(reply.Payload.Message, "sharing violation") {
		t.Fatalf("raw filesystem detail reached operator message: %q", reply.Payload.Message)
	}
}
