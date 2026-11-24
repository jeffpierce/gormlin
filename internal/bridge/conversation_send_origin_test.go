package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxSendProbe struct {
	*fakeAuthority
	cmd seam.InboxSubmit
}

func (p *inboxSendProbe) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	p.cmd = cmd
	return seam.InboxItem{ConversationID: cmd.ConversationID, ItemID: cmd.ItemID}, nil
}

func (*inboxSendProbe) StopConversation(context.Context, seam.AttachmentCoordinate, seam.InboxStopIntent) (seam.CancelOutcome, error) {
	panic("send must not call Stop")
}

type inboxSendStore struct {
	*fakeStore
	seam.InboxStore
}

func TestPageInboxSubmitUsesHostAttachment(t *testing.T) {
	cases := []struct {
		mode string
		hint string
	}{
		{mode: "accumulate"},
		{mode: "interrupt"},
		{mode: "interrupt", hint: `,"attachment_id":"stale","attachment_revision":1,"endpoint":{"endpoint_id":"other"},"origin":{"kind":"work"}`},
	}
	for _, tc := range cases {
		deps := guiDeps(&fakeAuthority{})
		probe := &inboxSendProbe{fakeAuthority: &fakeAuthority{}}
		deps.Authority, deps.Store = probe, &inboxSendStore{}
		raw := json.RawMessage(`{"conversation_id":"conv","item_id":"item","content":{"blocks":[]},"mode":"` + tc.mode + `"` + tc.hint + `}`)
		_, err := conversationInboxRequest(context.Background(), Envelope{SchemaVersion: SchemaInboxSubmit, Payload: raw}, deps, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		cmd := probe.cmd
		if cmd.Endpoint != *deps.Endpoint || cmd.AttachmentID != "host-attachment" || cmd.AttachmentRevision != 3 ||
			cmd.ConversationID != "conv" || cmd.ItemID != "item" || cmd.Mode != tc.mode || !cmd.ExactTarget {
			t.Fatalf("wrong admitted address for mode %s: %+v", tc.mode, cmd)
		}
	}
}
