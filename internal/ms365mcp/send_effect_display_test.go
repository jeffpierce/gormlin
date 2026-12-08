package ms365mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewedMailDisplaysLiteralFieldsAndPassesResponseOptions(t *testing.T) {
	raw := json.RawMessage(`{"includeHeaders":true,"excludeResponse":false,"body":{"SaveToSentItems":false,"Message":{"subject":"Q4 & next <draft>","body":{"contentType":"text","content":"Hello & welcome\nSecond <line>"},"toRecipients":[{"emailAddress":{"name":"Alice & Co","address":"alice@example.test"}}],"ccRecipients":[{"emailAddress":{"name":"Robin","address":"robin@example.test"}}],"bccRecipients":[{"emailAddress":{"address":"archive@example.test"}}],"importance":"high","isDeliveryReceiptRequested":true}}}`)
	to, description, err := describeSend("send-mail", raw)
	if err != nil || len(to) != 3 {
		t.Fatalf("recipients=%v details=%s error=%v", to, description, err)
	}
	for i, want := range []string{"To: Alice & Co <alice@example.test>", "Cc: Robin <robin@example.test>", "Bcc: archive@example.test"} {
		if to[i] != want {
			t.Errorf("recipient %d: %q", i, to[i])
		}
	}
	for _, want := range []string{"Subject: Q4 & next <draft>", "Hello & welcome\n", "Second <line>", "won’t be saved to Sent Items", "Importance: high", "Delivery receipt requested: Yes"} {
		if !strings.Contains(description, want) {
			t.Errorf("missing %q from %q", want, description)
		}
	}
	for _, unwanted := range []string{`\u0026`, `\n`, "includeHeaders", "excludeResponse"} {
		if strings.Contains(description, unwanted) {
			t.Errorf("unexpected %q in %q", unwanted, description)
		}
	}
}

func TestReviewedInviteShowsMeetingOptionsAndAttendeeDetails(t *testing.T) {
	raw := json.RawMessage(`{"excludeResponse":true,"body":{"subject":"Planning","start":{"dateTime":"2030-01-01T10:00:00","timeZone":"Pacific Standard Time"},"end":{"dateTime":"2030-01-01T10:30:00","timeZone":"UTC"},"location":{"displayName":"Room 4","address":{"street":"123 Example Road"}},"isOnlineMeeting":true,"allowNewTimeProposals":false,"attendees":[{"type":"optional","emailAddress":{"address":"alice@example.test","name":"Alice"}}],"body":{"contentType":"html","content":"<p>Agenda & notes</p>\n<p>Topic 2</p>"}}}`)
	to, description, err := describeSend("create-calendar-event", raw)
	if err != nil || len(to) != 1 || !strings.Contains(to[0], "Alice <alice@example.test>") {
		t.Fatalf("recipients=%v details=%s error=%v", to, description, err)
	}
	for _, want := range []string{"2030-01-01T10:00:00 (Pacific Standard Time)", "2030-01-01T10:30:00 (UTC)", "Room 4", "123 Example Road", "Online meeting: Yes", "Allow new time proposals: No", "HTML source", "<p>Agenda & notes</p>"} {
		if !strings.Contains(description, want) {
			t.Errorf("missing %q from %q", want, description)
		}
	}
}

func TestReviewedFieldsRefuseUnknownAndUninspectableWithExactField(t *testing.T) {
	base := `{"body":{"Message":{"subject":"Hi","body":{"contentType":"text","content":"Hey"},"toRecipients":[{"emailAddress":{"address":"a@example.test"}}],%s}}}`
	for _, tt := range []struct{ field, value string }{{"attachments", `[{"id":"mutable-reference"}]`}, {"subjectAlias", `"hidden"`}} {
		raw := strings.Replace(base, "%s", `"`+tt.field+`":`+tt.value, 1)
		if _, _, err := describeSend("send-mail", json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "body.Message."+tt.field) {
			t.Errorf("field %s: wrong refusal %v", tt.field, err)
		}
	}
}

func TestReviewedResponseFlagsSurviveToExactWireArguments(t *testing.T) {
	route := reviewedPresetSend(NewLayout(t.TempDir()), "send-mail", func(context.Context, seam.MCPServerConfig) (sendAccount, error) {
		return sendAccount{ID: "known.home", Username: "sender@example.test"}, nil
	})
	raw := json.RawMessage(`{"includeHeaders":true,"excludeResponse":false,"body":{"Message":{"subject":"Test","body":{"contentType":"text","content":"Witness"},"toRecipients":[{"emailAddress":{"address":"alice@example.test"}}]}}}`)
	bound, err := route.Bind(context.Background(), seam.MCPServerConfig{}, raw)
	if err != nil {
		t.Fatal(err)
	}
	var wire sendObject
	if json.Unmarshal(bound.Arguments, &wire) != nil || string(wire["includeHeaders"]) != "true" || string(wire["excludeResponse"]) != "false" || string(wire["account"]) != `"known.home"` {
		t.Fatalf("unsound wire binding: %s", bound.Arguments)
	}
	if strings.Contains(bound.Content, "includeHeaders") || strings.Contains(bound.Content, "excludeResponse") ||
		strings.Contains(string(bound.EffectArguments), "includeHeaders") || strings.Contains(string(bound.EffectArguments), "excludeResponse") {
		t.Fatal("response-only flags became an effect")
	}
	if !strings.Contains(string(bound.EffectArguments), `"account":"known.home"`) {
		t.Fatal("effect identity dropped the actual account")
	}
}

func TestReviewedMailShowsFromAndAdvancedProperties(t *testing.T) {
	route := reviewedPresetSend(NewLayout(t.TempDir()), "send-mail", func(context.Context, seam.MCPServerConfig) (sendAccount, error) {
		return sendAccount{ID: "known.home", Username: "sender@example.test"}, nil
	})
	raw := json.RawMessage(`{"body":{"Message":{"from":{"emailAddress":{"name":"Shared","address":"shared@example.test"}},"toRecipients":[{"emailAddress":{"address":"alice@example.test"}}],"singleValueExtendedProperties":[{"id":"String 0x1234","value":"a & b"}],"multiValueExtendedProperties":[{"id":"StringArray 0x1235","value":["one","two"]}],"internetMessageHeaders":[{"name":"X-Example","value":"selected"}]}}}`)
	bound, err := route.Bind(context.Background(), seam.MCPServerConfig{}, raw)
	if err != nil || bound.From != "Shared <shared@example.test>" {
		t.Fatalf("From not bound: %q: %v", bound.From, err)
	}
	for _, want := range []string{"Advanced message properties:", "Id: String 0x1234", "Value: a & b", "Id: StringArray 0x1235", "Item 2: two", "Name: X-Example", "Value: selected"} {
		if !strings.Contains(bound.Content, want) {
			t.Errorf("missing %q from %q", want, bound.Content)
		}
	}
	if strings.Contains(bound.Content, "Requested From mailbox") || !strings.Contains(string(bound.Arguments), "String 0x1234") {
		t.Fatalf("mismatched card and wire: %q", bound.Content)
	}
}
