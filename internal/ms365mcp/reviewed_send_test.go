package ms365mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewedPresetBindsAccountAndMail(t *testing.T) {
	in := json.RawMessage(`{"body":{"Message":{"subject":"Hello","body":{"contentType":"text","content":"Exact body"},"toRecipients":[{"emailAddress":{"address":"reader@example.test"}}],"bccRecipients":[{"emailAddress":{"address":"blind@example.test"}}]},"SaveToSentItems":true}}`)
	l := NewLayout(t.TempDir())
	probe := func(context.Context, seam.MCPServerConfig) (sendAccount, bool) {
		return sendAccount{ID: "stable.home", Username: "owner@example.test"}, true
	}
	route := reviewedPresetSend(l, "send-mail", probe)
	got, err := route.Bind(context.Background(), seam.MCPServerConfig{}, in)
	if err != nil || got.Account != "owner@example.test" || !strings.Contains(string(got.Arguments), `"account":"stable.home"`) ||
		!strings.Contains(got.Content, "Exact body") || len(got.Recipients) != 2 || got.Recipients[1] != "Bcc: blind@example.test" {
		t.Fatalf("bad effect: %+v, %v", got, err)
	}
	if err := got.Recheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"account":"different",`, `"Account":"different",`, `"Message":{},`} {
		bad := json.RawMessage("{" + field + string(in[1:]))
		if _, err := route.Bind(context.Background(), seam.MCPServerConfig{}, bad); err == nil {
			t.Fatalf("accepted unreviewed field %s", field)
		}
	}
}

func TestReviewedCalendarRequiresLiteralAttendeesAndTime(t *testing.T) {
	in := json.RawMessage(`{"body":{"subject":"A meeting","start":{"dateTime":"2030-01-01T10:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-01T10:30:00","timeZone":"UTC"},"attendees":[{"type":"required","emailAddress":{"address":"reader@example.test"}}]}}`)
	recipients, content, err := describeSend("create-calendar-event", in)
	if err != nil || len(recipients) != 1 || !strings.Contains(content, "2030-01-01T10:30:00") {
		t.Fatalf("bad invite: %v %q %v", recipients, content, err)
	}
	if _, _, err := describeSend("create-calendar-event", json.RawMessage(strings.Replace(string(in), "reader@example.test", "My team", 1))); err == nil {
		t.Fatal("accepted unresolved attendee")
	}
}

func TestReviewedAccountRequiresTheActualSelectedIdentity(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"accounts":[{"id":"only.home","username":"owner@example.test"}]}`, "only.home"},
		{`{"accounts":[{"id":"one.home","username":"one@example.test"},{"id":"two.home","username":"two@example.test","selected":true}]}`, "two.home"},
		{`{"accounts":[{"id":"one.home","username":"one@example.test"},{"id":"two.home","username":"two@example.test"}]}`, ""},
		{`{"accounts":[]}`, ""},
	} {
		if got, ok := parseSendAccount(tc.raw); ok != (tc.want != "") || got.ID != tc.want {
			t.Fatalf("wrong account %+v; want %q", got, tc.want)
		}
	}
}

func TestCalendarClassificationDoesNotPromptForAnOrdinaryAppointment(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"body":{"subject":"solo"}}`, false},
		{`{"body":{"attendees":[]}}`, false},
		{`{"body":{"attendees":[{}]}}`, true},
		{`{"body":{},"attendees":[{}]}`, true},
		{`{"body":{"Attendees":[{}]}}`, true},
		{`{"body":{"attendees":null}}`, true},
	} {
		if got := couldInvite(json.RawMessage(tc.raw)); got != tc.want {
			t.Fatalf("%s: got %v", tc.raw, got)
		}
	}
}

func TestReviewedBindingRejectsAccountChangeBeforeEffect(t *testing.T) {
	account := sendAccount{ID: "first.home", Username: "owner@example.test"}
	probe := func(context.Context, seam.MCPServerConfig) (sendAccount, bool) { return account, account.ID != "" }
	route := reviewedPresetSend(NewLayout(t.TempDir()), "send-mail", probe)
	args := json.RawMessage(`{"body":{"Message":{"subject":"s","body":{"contentType":"text","content":"safe"},"toRecipients":[{"emailAddress":{"address":"reader@example.test"}}]}}}`)
	bound, err := route.Bind(context.Background(), seam.MCPServerConfig{}, args)
	if err != nil {
		t.Fatal(err)
	}
	account.ID = "different.home"
	if bound.Recheck(context.Background()) == nil {
		t.Fatal("account changed under a pending approval")
	}
	account = sendAccount{}
	if bound.Recheck(context.Background()) == nil {
		t.Fatal("signed-out account retained an approval")
	}
}
